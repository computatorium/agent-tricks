//go:build windows

package awake

import "golang.org/x/sys/windows"

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

var getSystemPowerStatus = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

func windowsPower() (PowerState, error) {
	var status systemPowerStatus
	if r, _, err := getSystemPowerStatus.Call(uintptrOf(&status)); r == 0 {
		return PowerState{Percent: -1}, err
	}
	state := PowerState{Percent: -1, OnBattery: status.ACLineStatus == 0}
	if status.BatteryLifePercent <= 100 {
		state.Percent = int(status.BatteryLifePercent)
	}
	return state, nil
}
