//go:build windows

package main

import (
	"encoding/binary"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	procMAPISendMailW     = windows.NewLazySystemDLL("mapi32.dll").NewProc("MAPISendMailW")
	procAssocQueryStringW = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")
	procForegroundWindow  = user32Win.NewProc("GetForegroundWindow")
	procOpenClipboard     = user32Win.NewProc("OpenClipboard")
	procCloseClipboard    = user32Win.NewProc("CloseClipboard")
	procEmptyClipboard    = user32Win.NewProc("EmptyClipboard")
	procSetClipboardData  = user32Win.NewProc("SetClipboardData")
	clipboardKernel32     = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalAlloc       = clipboardKernel32.NewProc("GlobalAlloc")
	procGlobalLock        = clipboardKernel32.NewProc("GlobalLock")
	procGlobalUnlock      = clipboardKernel32.NewProc("GlobalUnlock")
	procGlobalFree        = clipboardKernel32.NewProc("GlobalFree")
	procCopyMemory        = clipboardKernel32.NewProc("RtlMoveMemory")
)

// The blank fields below are never set, but they hold the layout MAPISendMailW reads.
type mapiRecipient struct {
	_, class      uint32
	name, address *uint16
	_             uint32  // ulEIDSize
	_             uintptr // lpEntryID
}

type mapiAttachment struct {
	_, _, position uint32 // ulReserved, flFlags, nPosition
	path, _        *uint16
	_              uintptr // lpFileType
}

type mapiMessage struct {
	reserved                             uint32
	subject, body, kind, received, group *uint16
	flags                                uint32
	originator                           *mapiRecipient
	recipientCount                       uint32
	recipients                           *mapiRecipient
	attachmentCount                      uint32
	attachments                          *mapiAttachment
}

func reportWindow() uintptr {
	hwnd, _, _ := procForegroundWindow.Call()
	if isLauncherWindow(hwnd) {
		return hwnd
	}
	return launcherWindow()
}

func readRegistryString(root registry.Key, subkey, name string) (string, bool) {
	k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(name)
	if err != nil {
		return "", false
	}
	return val, true
}

func mapiClientRegistered() bool {
	return hasMAPIProvider(func(hkcu bool, subkey, name string) (string, bool) {
		root := registry.LOCAL_MACHINE
		if hkcu {
			root = registry.CURRENT_USER
		}
		return readRegistryString(root, subkey, name)
	})
}

func hasMAPIProvider(readVal func(hkcu bool, subkey, name string) (string, bool)) bool {
	const mailClientsKey = `SOFTWARE\Clients\Mail`
	client := ""
	for _, hkcu := range []bool{true, false} {
		if v, ok := readVal(hkcu, mailClientsKey, ""); ok {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				client = trimmed
				break
			}
		}
	}
	if client == "" {
		return false
	}
	clientKey := mailClientsKey + `\` + client
	for _, hkcu := range []bool{true, false} {
		for _, valName := range []string{"DLLPathEx", "DLLPath", "MSIComponentID"} {
			if v, ok := readVal(hkcu, clientKey, valName); ok && strings.TrimSpace(v) != "" {
				return true
			}
		}
	}
	return false
}

func composeReportMail(path, recipient, subject, body string) reportMailResult {
	hwnd := reportWindow()
	if hwnd == 0 || !mapiClientRegistered() || procMAPISendMailW.Find() != nil {
		return mailUnavailable
	}
	address, _ := windows.UTF16PtrFromString("SMTP:" + recipient)
	name, _ := windows.UTF16PtrFromString(recipient)
	title, _ := windows.UTF16PtrFromString(subject)
	text, _ := windows.UTF16PtrFromString(body)
	archive, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return mailUnavailable
	}
	message := mapiMessage{
		subject:         title,
		body:            text,
		recipientCount:  1,
		recipients:      &mapiRecipient{class: 1, name: name, address: address},
		attachmentCount: 1,
		attachments:     &mapiAttachment{position: ^uint32(0), path: archive},
	}
	const (
		mapiLogonUI   = 0x0001
		mapiDialog    = 0x0008
		mapiUserAbort = 1
	)
	result, _, _ := procMAPISendMailW.Call(0, hwnd, uintptr(unsafe.Pointer(&message)), mapiDialog|mapiLogonUI, 0)
	runtime.KeepAlive(&message)
	switch uint32(result) {
	case 0:
		return mailCompleted
	case mapiUserAbort:
		return mailCancelled
	default:
		return mailUnavailable
	}
}

func mailHandlerRegistered() bool {
	const assocProtocol = 0x1000
	const assocProgID = 20
	scheme, _ := windows.UTF16PtrFromString("mailto")
	var handler [512]uint16
	size := uint32(len(handler))
	result, _, _ := procAssocQueryStringW.Call(assocProtocol, assocProgID,
		uintptr(unsafe.Pointer(scheme)), 0, uintptr(unsafe.Pointer(&handler[0])), uintptr(unsafe.Pointer(&size)))
	return uint32(result) == 0 && handler[0] != 0
}

func copyReportFile(path string) bool {
	hwnd := reportWindow()
	filename, err := windows.UTF16FromString(path)
	if hwnd == 0 || err != nil {
		return false
	}
	const (
		dropFilesSize = 20
		cfHDrop       = 15
		gmemMoveable  = 0x0002
		gmemZeroInit  = 0x0040
	)
	data := make([]byte, dropFilesSize+(len(filename)+1)*2)
	binary.LittleEndian.PutUint32(data, dropFilesSize)
	binary.LittleEndian.PutUint32(data[16:], 1) // DROPFILES.fWide
	for i, unit := range filename {
		binary.LittleEndian.PutUint16(data[dropFilesSize+i*2:], unit)
	}
	handle, _, _ := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, uintptr(len(data)))
	if handle == 0 {
		return false
	}
	transferred := false
	defer func() {
		if !transferred {
			_, _, _ = procGlobalFree.Call(handle)
		}
	}()
	mem, _, _ := procGlobalLock.Call(handle)
	if mem == 0 {
		return false
	}
	_, _, _ = procCopyMemory.Call(mem, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	_, _, _ = procGlobalUnlock.Call(handle)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if opened, _, _ := procOpenClipboard.Call(hwnd); opened == 0 {
		return false
	}
	defer func() { _, _, _ = procCloseClipboard.Call() }()
	if emptied, _, _ := procEmptyClipboard.Call(); emptied == 0 {
		return false
	}
	set, _, _ := procSetClipboardData.Call(cfHDrop, handle)
	transferred = set != 0
	return transferred
}
