package fdsec

import "context"

// OverrideEnv names an explicit full path to FileDO (backward-compatible alias
// checked after DOCHT_FILEDO_EXE).
const OverrideEnv = "DOCHT_FILEDO"

// Locate finds FileDO: DOCHT_FILEDO_DISABLE short-circuits to NotFound; then
// DOCHT_FILEDO_EXE, legacy DOCHT_FILEDO, then hybrid shared vs carried tie-break
// via internal/filedoengine.
func Locate() (string, error) {
	r, err := locateResolved(context.Background())
	if err != nil {
		return "", err
	}
	return r.Exe, nil
}

// Available reports whether Locate finds FileDO.
func Available() bool {
	_, err := Locate()
	return err == nil
}
