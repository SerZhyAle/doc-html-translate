//go:build windows

// uia_windows.go implements a native Windows UI Automation (UIAutomationCore.dll) COM observer
// on a locked MTA OS thread. It reads live control properties (ToggleState, LiveSetting,
// AutomationId, ControlType, Name) and subscribes to UIA_LiveRegionChangedEventId (20024) and
// UIA_AutomationFocusChangedEventId (20005) without passing any VARIANT by value across Go's
// syscall boundary.

package main

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	oleaut32 = windows.NewLazySystemDLL("oleaut32.dll")

	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")

	procSysFreeString = oleaut32.NewProc("SysFreeString")
	procSysStringLen  = oleaut32.NewProc("SysStringLen")
	procVariantClear  = oleaut32.NewProc("VariantClear")
)

const (
	clsctxInprocServer = 0x1
	coinitMultiThread  = 0x0
	vtI4               = 3
	vtInt              = 22

	treeScopeDescendants = 4
	treeScopeSubtree     = 7

	uiaFocusChangedEventID      = 20005
	uiaLiveRegionChangedEventID = 20024
	uiaToggleStatePropertyID    = 30086
	uiaLiveSettingPropertyID    = 30135

	eNoInterface = uintptr(0x80004002)
)

var (
	clsidCUIAutomation = windows.GUID{
		Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201,
		Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e},
	}
	iidIUIAutomation = windows.GUID{
		Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a,
		Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee},
	}
	iidIUnknown = windows.GUID{
		Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000,
		Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidIUIAutomationEventHandler = windows.GUID{
		Data1: 0x146c3c17, Data2: 0xf12e, Data3: 0x4e22,
		Data4: [8]byte{0x8c, 0x27, 0xf8, 0x94, 0xb9, 0xb7, 0x9c, 0x69},
	}
	iidIUIAutomationFocusChangedEventHandler = windows.GUID{
		Data1: 0xc270f6b5, Data2: 0x5c69, Data3: 0x4290,
		Data4: [8]byte{0x97, 0x45, 0x7a, 0x7f, 0x97, 0x16, 0x94, 0x68},
	}
)

type uiaHandlerVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	HandleEvent    uintptr
}

type uiaHandlerObj struct {
	vtbl uintptr
	ref  atomic.Int32
}

var (
	uiaCallbackOnce  sync.Once
	uiaEventVtbl     uiaHandlerVtbl
	uiaFocusVtbl     uiaHandlerVtbl
	uiaHandlerRoutes sync.Map // handler uintptr -> *uiaHandlerTarget
)

type uiaHandlerTarget struct {
	iid windows.GUID
	obj *uiaHandlerObj
	obs *winUIAObserver
}

func ensureUIACallbacks() {
	uiaCallbackOnce.Do(func() {
		qi := syscall.NewCallback(uiaQueryInterfaceCB)
		ar := syscall.NewCallback(uiaAddRefCB)
		rl := syscall.NewCallback(uiaReleaseCB)
		uiaEventVtbl = uiaHandlerVtbl{
			QueryInterface: qi,
			AddRef:         ar,
			Release:        rl,
			HandleEvent:    syscall.NewCallback(uiaHandleAutoEventCB),
		}
		uiaFocusVtbl = uiaHandlerVtbl{
			QueryInterface: qi,
			AddRef:         ar,
			Release:        rl,
			HandleEvent:    syscall.NewCallback(uiaHandleFocusEventCB),
		}
	})
}

func rawPtr(u uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&u))
}

func uiaQueryInterfaceCB(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return uintptr(windows.E_POINTER)
	}
	*(*uintptr)(rawPtr(ppv)) = 0
	if riid == 0 {
		return eNoInterface
	}
	targetRaw, ok := uiaHandlerRoutes.Load(this)
	if !ok {
		return eNoInterface
	}
	target := targetRaw.(*uiaHandlerTarget)
	want := *(*windows.GUID)(rawPtr(riid))
	if want == iidIUnknown || want == target.iid {
		*(*uintptr)(rawPtr(ppv)) = this
		target.obj.ref.Add(1)
		return 0
	}
	return eNoInterface
}

func uiaAddRefCB(this uintptr) uintptr {
	targetRaw, ok := uiaHandlerRoutes.Load(this)
	if !ok {
		return 1
	}
	return uintptr(targetRaw.(*uiaHandlerTarget).obj.ref.Add(1))
}

func uiaReleaseCB(this uintptr) uintptr {
	targetRaw, ok := uiaHandlerRoutes.Load(this)
	if !ok {
		return 0
	}
	v := targetRaw.(*uiaHandlerTarget).obj.ref.Add(-1)
	if v < 0 {
		return 0
	}
	return uintptr(v)
}

func uiaHandleAutoEventCB(this, sender, eventID uintptr) uintptr {
	targetRaw, ok := uiaHandlerRoutes.Load(this)
	if !ok || sender == 0 {
		return 0
	}
	obs := targetRaw.(*uiaHandlerTarget).obs
	if int32(eventID) == uiaLiveRegionChangedEventID {
		obs.recordElementEvent("live-region", sender)
	}
	return 0
}

func uiaHandleFocusEventCB(this, sender uintptr) uintptr {
	targetRaw, ok := uiaHandlerRoutes.Load(this)
	if !ok || sender == 0 {
		return 0
	}
	targetRaw.(*uiaHandlerTarget).obs.recordElementEvent("focus", sender)
	return 0
}

func comVtbl(obj uintptr) *[128]uintptr {
	vtblPtr := *(*uintptr)(rawPtr(obj))
	return (*[128]uintptr)(rawPtr(vtblPtr))
}

func comRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	_, _, _ = syscall.SyscallN(comVtbl(obj)[2], obj)
}

func hrErr(op string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s: HRESULT 0x%08x", op, uint32(hr))
}

func readBSTRAndFree(bstr uintptr) string {
	if bstr == 0 {
		return ""
	}
	defer func() { _, _, _ = procSysFreeString.Call(bstr) }()
	n, _, _ := procSysStringLen.Call(bstr)
	if n == 0 {
		return ""
	}
	s := unsafe.Slice((*uint16)(rawPtr(bstr)), int(n))
	return windows.UTF16ToString(s)
}

func uiaElementStringProp(elem uintptr, vtblIndex int) string {
	var bstr uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(elem)[vtblIndex], elem, uintptr(unsafe.Pointer(&bstr)))
	if int32(hr) < 0 {
		return ""
	}
	return readBSTRAndFree(bstr)
}

func uiaElementControlType(elem uintptr) int32 {
	var ct int32
	hr, _, _ := syscall.SyscallN(comVtbl(elem)[21], elem, uintptr(unsafe.Pointer(&ct)))
	if int32(hr) < 0 {
		return 0
	}
	return ct
}

func uiaElementInt32Property(elem uintptr, propID int32) (int32, bool) {
	var v [3]uint64 // 24-byte VARIANT buffer (vt at offset 0, lVal at offset 8 on both 386 and amd64)
	hr, _, _ := syscall.SyscallN(comVtbl(elem)[10], elem, uintptr(propID), uintptr(unsafe.Pointer(&v[0])))
	if int32(hr) < 0 {
		return 0, false
	}
	defer func() { _, _, _ = procVariantClear.Call(uintptr(unsafe.Pointer(&v[0]))) }()
	vt := *(*uint16)(unsafe.Pointer(&v[0]))
	if vt != vtI4 && vt != vtInt {
		return 0, false
	}
	val := *(*int32)(unsafe.Pointer(&v[1]))
	return val, true
}

func uiaBuildControlInfo(elem uintptr, automationID string) uiaControlInfo {
	info := uiaControlInfo{
		Found:        true,
		AutomationID: automationID,
		Name:         uiaElementStringProp(elem, 23),
		ControlType:  uiaElementControlType(elem),
		ToggleState:  -1,
		LiveSetting:  0,
	}
	if info.AutomationID == "" {
		info.AutomationID = uiaElementStringProp(elem, 29)
	}
	if ts, ok := uiaElementInt32Property(elem, uiaToggleStatePropertyID); ok {
		info.ToggleState = ts
	}
	if ls, ok := uiaElementInt32Property(elem, uiaLiveSettingPropertyID); ok {
		info.LiveSetting = ls
	}
	return info
}

type uiaReq struct {
	fn   func()
	done chan struct{}
}

type winUIAObserver struct {
	hwnd      uintptr
	startedAt time.Time
	reqs      chan uiaReq
	closed    atomic.Bool

	mu     sync.Mutex
	events []uiaEvent

	elemCount int

	autoPtr   uintptr
	rootElem  uintptr
	trueCond  uintptr
	liveObj   *uiaHandlerObj
	focusObj  *uiaHandlerObj
	pinner    runtime.Pinner
	workerEnd chan struct{}
}

func (o *winUIAObserver) recordElementEvent(kind string, sender uintptr) {
	aid := uiaElementStringProp(sender, 29)
	name := uiaElementStringProp(sender, 23)
	ct := uiaElementControlType(sender)
	ls, _ := uiaElementInt32Property(sender, uiaLiveSettingPropertyID)

	o.mu.Lock()
	o.events = append(o.events, uiaEvent{
		Kind:         kind,
		AutomationID: aid,
		ControlType:  ct,
		Name:         name,
		LiveSetting:  ls,
		AtMs:         time.Since(o.startedAt).Milliseconds(),
	})
	o.mu.Unlock()
}

func (o *winUIAObserver) do(fn func()) error {
	if o.closed.Load() {
		return errors.New("UIA observer closed")
	}
	req := uiaReq{fn: fn, done: make(chan struct{})}
	select {
	case o.reqs <- req:
	case <-o.workerEnd:
		return errors.New("UIA MTA worker stopped")
	}
	select {
	case <-req.done:
		return nil
	case <-o.workerEnd:
		return errors.New("UIA MTA worker stopped")
	}
}

func (o *winUIAObserver) ElementCount() int {
	return o.elemCount
}

func (o *winUIAObserver) Events() []uiaEvent {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]uiaEvent, len(o.events))
	copy(out, o.events)
	return out
}

func (o *winUIAObserver) QueryControl(automationID string) (uiaControlInfo, error) {
	if automationID == "" {
		return uiaControlInfo{}, fmt.Errorf("automationID is empty")
	}
	var res uiaControlInfo
	var qerr error
	if err := o.do(func() {
		var arr uintptr
		hr, _, _ := syscall.SyscallN(comVtbl(o.rootElem)[6], o.rootElem, uintptr(treeScopeDescendants), o.trueCond, uintptr(unsafe.Pointer(&arr)))
		if err := hrErr("IUIAutomationElement.FindAll", hr); err != nil {
			qerr = err
			return
		}
		if arr == 0 {
			return
		}
		defer comRelease(arr)
		var n int32
		hr, _, _ = syscall.SyscallN(comVtbl(arr)[3], arr, uintptr(unsafe.Pointer(&n)))
		if err := hrErr("IUIAutomationElementArray.get_Length", hr); err != nil {
			qerr = err
			return
		}
		for i := int32(0); i < n; i++ {
			var elem uintptr
			hr, _, _ := syscall.SyscallN(comVtbl(arr)[4], arr, uintptr(i), uintptr(unsafe.Pointer(&elem)))
			if int32(hr) < 0 || elem == 0 {
				continue
			}
			aid := uiaElementStringProp(elem, 29)
			if aid == automationID {
				res = uiaBuildControlInfo(elem, aid)
				comRelease(elem)
				return
			}
			comRelease(elem)
		}
	}); err != nil {
		return uiaControlInfo{}, err
	}
	return res, qerr
}

func (o *winUIAObserver) countDescendantsOnMTA() (int, error) {
	var arr uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(o.rootElem)[6], o.rootElem, uintptr(treeScopeDescendants), o.trueCond, uintptr(unsafe.Pointer(&arr)))
	if err := hrErr("IUIAutomationElement.FindAll", hr); err != nil {
		return 0, err
	}
	if arr == 0 {
		return 0, nil
	}
	defer comRelease(arr)
	var n int32
	hr, _, _ = syscall.SyscallN(comVtbl(arr)[3], arr, uintptr(unsafe.Pointer(&n)))
	if err := hrErr("IUIAutomationElementArray.get_Length", hr); err != nil {
		return 0, err
	}
	return int(n), nil
}

func (o *winUIAObserver) Close() error {
	if !o.closed.CompareAndSwap(false, true) {
		return nil
	}
	close(o.reqs)
	<-o.workerEnd
	return nil
}

func startUIAObserver(hwnd uintptr) (uiaObserver, error) {
	if hwnd == 0 {
		return nil, cannotVerify(errors.New("UIA observer requires a non-zero HWND"))
	}
	ensureUIACallbacks()
	obs := &winUIAObserver{
		hwnd:      hwnd,
		startedAt: time.Now(),
		reqs:      make(chan uiaReq, 8),
		workerEnd: make(chan struct{}),
	}
	initDone := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(obs.workerEnd)

		hr, _, _ := procCoInitializeEx.Call(0, coinitMultiThread)
		coInitialized := int32(hr) == 0 || int32(hr) == 1
		if int32(hr) < 0 && hr != 0x80010106 {
			initDone <- hrErr("CoInitializeEx", hr)
			return
		}
		defer func() {
			if coInitialized {
				_, _, _ = procCoUninitialize.Call()
			}
		}()

		var autoPtr uintptr
		hr, _, _ = procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidCUIAutomation)),
			0,
			clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIUIAutomation)),
			uintptr(unsafe.Pointer(&autoPtr)),
		)
		if err := hrErr("CoCreateInstance(CUIAutomation)", hr); err != nil {
			initDone <- err
			return
		}
		obs.autoPtr = autoPtr

		var rootElem uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(autoPtr)[6], autoPtr, hwnd, uintptr(unsafe.Pointer(&rootElem)))
		if err := hrErr("IUIAutomation.ElementFromHandle", hr); err != nil {
			comRelease(autoPtr)
			initDone <- err
			return
		}
		obs.rootElem = rootElem

		var trueCond uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(autoPtr)[21], autoPtr, uintptr(unsafe.Pointer(&trueCond)))
		if err := hrErr("IUIAutomation.CreateTrueCondition", hr); err != nil {
			comRelease(rootElem)
			comRelease(autoPtr)
			initDone <- err
			return
		}
		obs.trueCond = trueCond

		// Wait up to 2.5 s (10 retries x 250 ms) for Edge/Chromium to expose >= 10 UIA descendants.
		for attempt := 0; attempt < 10; attempt++ {
			n, _ := obs.countDescendantsOnMTA()
			obs.elemCount = n
			if n >= 10 {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}

		obs.pinner.Pin(&uiaEventVtbl)
		obs.pinner.Pin(&uiaFocusVtbl)
		obs.liveObj = &uiaHandlerObj{vtbl: uintptr(unsafe.Pointer(&uiaEventVtbl))}
		obs.liveObj.ref.Store(1)
		obs.focusObj = &uiaHandlerObj{vtbl: uintptr(unsafe.Pointer(&uiaFocusVtbl))}
		obs.focusObj.ref.Store(1)
		obs.pinner.Pin(obs.liveObj)
		obs.pinner.Pin(obs.focusObj)

		livePtr := uintptr(unsafe.Pointer(obs.liveObj))
		focusPtr := uintptr(unsafe.Pointer(obs.focusObj))
		uiaHandlerRoutes.Store(livePtr, &uiaHandlerTarget{iid: iidIUIAutomationEventHandler, obj: obs.liveObj, obs: obs})
		uiaHandlerRoutes.Store(focusPtr, &uiaHandlerTarget{iid: iidIUIAutomationFocusChangedEventHandler, obj: obs.focusObj, obs: obs})

		hr, _, _ = syscall.SyscallN(
			comVtbl(autoPtr)[32], autoPtr,
			uintptr(uiaLiveRegionChangedEventID), rootElem, uintptr(treeScopeSubtree), 0, livePtr,
		)
		liveErr := hrErr("AddAutomationEventHandler(LiveRegionChanged)", hr)

		hr, _, _ = syscall.SyscallN(
			comVtbl(autoPtr)[39], autoPtr,
			0, focusPtr,
		)
		focusErr := hrErr("AddFocusChangedEventHandler", hr)

		if liveErr != nil || focusErr != nil {
			_, _, _ = syscall.SyscallN(comVtbl(autoPtr)[41], autoPtr)
			uiaHandlerRoutes.Delete(livePtr)
			uiaHandlerRoutes.Delete(focusPtr)
			obs.pinner.Unpin()
			comRelease(trueCond)
			comRelease(rootElem)
			comRelease(autoPtr)
			if liveErr != nil {
				initDone <- liveErr
			} else {
				initDone <- focusErr
			}
			return
		}

		initDone <- nil

		for req := range obs.reqs {
			req.fn()
			close(req.done)
		}

		_, _, _ = syscall.SyscallN(comVtbl(autoPtr)[41], autoPtr) // RemoveAllEventHandlers
		uiaHandlerRoutes.Delete(livePtr)
		uiaHandlerRoutes.Delete(focusPtr)
		obs.pinner.Unpin()
		comRelease(trueCond)
		comRelease(rootElem)
		comRelease(autoPtr)
	}()

	if err := <-initDone; err != nil {
		return nil, err
	}
	return obs, nil
}

// queryUIARootName initializes CUIAutomation on an MTA thread, fetches GetRootElement(), and
// reads its CurrentName. Used by unit tests without requiring a separate browser window.
func queryUIARootName() (string, error) {
	ensureUIACallbacks()
	type out struct {
		name string
		err  error
	}
	ch := make(chan out, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeEx.Call(0, coinitMultiThread)
		coInitialized := int32(hr) == 0 || int32(hr) == 1
		if int32(hr) < 0 && hr != 0x80010106 {
			ch <- out{err: hrErr("CoInitializeEx", hr)}
			return
		}
		defer func() {
			if coInitialized {
				_, _, _ = procCoUninitialize.Call()
			}
		}()

		var autoPtr uintptr
		hr, _, _ = procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidCUIAutomation)),
			0,
			clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIUIAutomation)),
			uintptr(unsafe.Pointer(&autoPtr)),
		)
		if err := hrErr("CoCreateInstance(CUIAutomation)", hr); err != nil {
			ch <- out{err: err}
			return
		}
		defer comRelease(autoPtr)

		var rootElem uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(autoPtr)[5], autoPtr, uintptr(unsafe.Pointer(&rootElem))) // GetRootElement
		if err := hrErr("IUIAutomation.GetRootElement", hr); err != nil {
			ch <- out{err: err}
			return
		}
		defer comRelease(rootElem)

		name := uiaElementStringProp(rootElem, 23)
		ch <- out{name: name}
	}()
	r := <-ch
	return r.name, r.err
}
