//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	powrprofDLL              = windows.NewLazySystemDLL("powrprof.dll")
	procCallNtPowerInfo      = powrprofDLL.NewProc("CallNtPowerInformation")
	procProcessIdToSessionId = kernel32.NewProc("ProcessIdToSessionId")
)

const (
	systemPowerCapabilitiesInfoLevel = 4
	wmPowerBroadcast                 = 0x0218
	pbtApmSuspend                    = 0x0004
	pbtApmResumeSuspend              = 0x0007
	pbtApmResumeAutomatic            = 0x0012
	hwndBroadcast                    = 0xFFFF
)

type powerCapabilities struct {
	SystemS1         bool   `json:"system_s1"`
	SystemS2         bool   `json:"system_s2"`
	SystemS3         bool   `json:"system_s3"`
	SystemS4         bool   `json:"system_s4"`
	AoAc             bool   `json:"aoac"`
	HiberFilePresent bool   `json:"hiber_file_present"`
	Summary          string `json:"summary"`
}

// systemPowerCapabilities mirrors Windows SYSTEM_POWER_CAPABILITIES (76 bytes on x86/x64).
type systemPowerCapabilities struct {
	PowerButtonPresent     byte
	SleepButtonPresent     byte
	LidPresent             byte
	SystemS1               byte
	SystemS2               byte
	SystemS3               byte
	SystemS4               byte
	SystemS5               byte
	HiberFilePresent       byte
	FullWake               byte
	VideoDimPresent        byte
	ApmPresent             byte
	UpsPresent             byte
	ThermalControl         byte
	ProcessorThrottle      byte
	ProcessorMinThrottle   byte
	ProcessorMaxThrottle   byte
	FastSystemS4           byte
	Hiberboot              byte
	WakeAlarmAc            byte
	WakeAlarmDc            byte
	Spare2                 [3]byte
	DiskSpinDown           uint32
	HiberFileType          byte
	AoAc                   byte
	Spare3                 [2]byte
	SystemBatteriesPresent byte
	BatteriesAreShortTerm  byte
	Pad                    [2]byte
	BatteriesScale         [3][2]uint32
	AcOnLineWake           int32
	SoftLidWake            int32
	RtcWake                int32
	MinDeviceWakeState     int32
	DefaultLowLatencyWake  int32
}

type powerDriver interface {
	capabilities() powerCapabilities
	suspendAndResume(ctx context.Context, hold time.Duration, allowTSDiscon bool) (usedTSCon bool, detail string, err error)
}

type windowsPowerDriver struct{}

var s12PowerDriver powerDriver = windowsPowerDriver{}

func (windowsPowerDriver) capabilities() powerCapabilities {
	return queryPowerCapabilities()
}

func (windowsPowerDriver) suspendAndResume(ctx context.Context, hold time.Duration, allowTSDiscon bool) (bool, string, error) {
	if err := broadcastPowerEvent(pbtApmSuspend); err != nil {
		return false, "", fmt.Errorf("broadcast PBT_APMSUSPEND: %w", err)
	}
	usedTSCon := false
	detail := "WM_POWERBROADCAST(PBT_APMSUSPEND -> PBT_APMRESUMEAUTOMATIC/PBT_APMRESUMESUSPEND)"
	if allowTSDiscon {
		tsUsed, tsDetail, err := triggerSessionDisconnectAndReconnect(ctx, hold)
		if err != nil {
			_ = broadcastPowerEvent(pbtApmResumeAutomatic)
			_ = broadcastPowerEvent(pbtApmResumeSuspend)
			return tsUsed, tsDetail, err
		}
		usedTSCon = tsUsed
		if tsDetail != "" {
			detail += "; " + tsDetail
		}
	} else {
		select {
		case <-ctx.Done():
			return false, detail, ctx.Err()
		case <-time.After(hold):
		}
	}
	if err := broadcastPowerEvent(pbtApmResumeAutomatic); err != nil {
		return usedTSCon, detail, fmt.Errorf("broadcast PBT_APMRESUMEAUTOMATIC: %w", err)
	}
	if err := broadcastPowerEvent(pbtApmResumeSuspend); err != nil {
		return usedTSCon, detail, fmt.Errorf("broadcast PBT_APMRESUMESUSPEND: %w", err)
	}
	return usedTSCon, detail, nil
}

func queryPowerCapabilities() powerCapabilities {
	var raw systemPowerCapabilities
	status, _, _ := procCallNtPowerInfo.Call(
		systemPowerCapabilitiesInfoLevel,
		0, 0,
		uintptr(unsafe.Pointer(&raw)),
		unsafe.Sizeof(raw),
	)
	if status != 0 {
		return powerCapabilities{Summary: fmt.Sprintf("CallNtPowerInformation failed (0x%x)", uint32(status))}
	}
	caps := powerCapabilities{
		SystemS1:         raw.SystemS1 != 0,
		SystemS2:         raw.SystemS2 != 0,
		SystemS3:         raw.SystemS3 != 0,
		SystemS4:         raw.SystemS4 != 0,
		AoAc:             raw.AoAc != 0,
		HiberFilePresent: raw.HiberFilePresent != 0,
	}
	var supported []string
	for _, item := range []struct {
		ok   bool
		name string
	}{
		{caps.SystemS1, "S1"},
		{caps.SystemS2, "S2"},
		{caps.SystemS3, "S3"},
		{caps.SystemS4, "S4/Hibernate"},
		{caps.AoAc, "S0ix/ModernStandby"},
	} {
		if item.ok {
			supported = append(supported, item.name)
		}
	}
	if len(supported) == 0 {
		caps.Summary = "none (Hyper-V VM firmware exposes no ACPI S1/S2/S3/S4/S0ix sleep states)"
	} else {
		caps.Summary = strings.Join(supported, ", ")
	}
	return caps
}

func broadcastPowerEvent(event uintptr) error {
	var res uintptr
	r, _, err := procSendMessageTimeoutW.Call(
		hwndBroadcast,
		wmPowerBroadcast,
		event,
		0,
		smtoAbortIfHung,
		2000,
		uintptr(unsafe.Pointer(&res)),
	)
	if r == 0 {
		return fmt.Errorf("SendMessageTimeout(WM_POWERBROADCAST=0x%x): %v", event, err)
	}
	return nil
}

func currentSessionID() (uint32, error) {
	var sid uint32
	r, _, err := procProcessIdToSessionId.Call(uintptr(os.Getpid()), uintptr(unsafe.Pointer(&sid)))
	if r == 0 {
		return 0, fmt.Errorf("ProcessIdToSessionId: %v", err)
	}
	return sid, nil
}

// triggerSessionDisconnectAndReconnect schedules a one-shot SYSTEM task to reattach Console
// Session via `tscon <sid> /dest:console`, disconnects the session via `tsdiscon <sid>`, and
// waits for the input desktop to return to Default.
func triggerSessionDisconnectAndReconnect(ctx context.Context, hold time.Duration) (bool, string, error) {
	sid, err := currentSessionID()
	if err != nil || sid == 0 {
		return false, fmt.Sprintf("session=%d (non-interactive; skipped tsdiscon)", sid), nil
	}
	holdSecs := int(hold.Seconds())
	if holdSecs < 2 {
		holdSecs = 2
	}
	const taskName = "AuditStandS12Reconnect"
	_, _ = exec.CommandContext(ctx, "schtasks", "/Delete", "/TN", taskName, "/F").CombinedOutput()
	defer func() {
		_, _ = exec.Command("schtasks", "/Delete", "/TN", taskName, "/F").CombinedOutput()
	}()
	trCmd := fmt.Sprintf(`cmd /c ping -n %d 127.0.0.1 >nul & tscon %d /dest:console`, holdSecs+1, sid)
	createOut, err := exec.CommandContext(ctx, "schtasks", "/Create", "/TN", taskName, "/TR", trCmd, "/SC", "ONCE", "/ST", "23:59", "/RU", "SYSTEM", "/F").CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("schtasks /Create failed (%v: %s); skipped tsdiscon", err, strings.TrimSpace(string(createOut))), nil
	}
	runOut, err := exec.CommandContext(ctx, "schtasks", "/Run", "/TN", taskName).CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("schtasks /Run failed (%v: %s); skipped tsdiscon", err, strings.TrimSpace(string(runOut))), nil
	}
	discOut, err := exec.CommandContext(ctx, "tsdiscon", fmt.Sprintf("%d", sid)).CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("tsdiscon %d failed (%v: %s)", sid, err, strings.TrimSpace(string(discOut))), err
	}

	// Wait past the scheduled SYSTEM `ping -n <hold+1> & tscon` delay before polling so an
	// async tsdiscon return never races ahead of the actual disconnect/reconnect cycle.
	select {
	case <-ctx.Done():
		return true, "session disconnected/reconnected (tsdiscon+tscon)", ctx.Err()
	case <-time.After(hold + time.Second):
	}

	consec := 0
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return true, "session disconnected/reconnected (tsdiscon+tscon)", ctx.Err()
		}
		if desktopUnlocked() == nil {
			consec++
			if consec >= 2 {
				return true, fmt.Sprintf("session %d disconnected and reconnected via SYSTEM tscon", sid), nil
			}
		} else {
			consec = 0
		}
		time.Sleep(250 * time.Millisecond)
	}
	return true, fmt.Sprintf("session %d tscon completed but desktop remained locked past timeout", sid), fmt.Errorf("desktop remained locked after tscon reconnect")
}
