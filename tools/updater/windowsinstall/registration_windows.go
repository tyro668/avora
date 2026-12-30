package windowsinstall

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const (
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\{6F1D2B57-3C4A-4E8B-9A51-0D7C2E9F4B13}_is1`
	installKey   = `Software\dev.avora\Desktop`
)

func regKey(hive registry.Key, key string, view uint32) (registry.Key, error) {
	k, err := registry.OpenKey(hive, key, registry.QUERY_VALUE|view)
	if errors.Is(err, registry.ErrNotExist) {
		return 0, nil
	}
	return k, err
}

func value(k registry.Key, name string) string {
	v, kind, err := k.GetStringValue(name)
	if err != nil || kind != registry.SZ {
		return ""
	}
	return v
}

func registration(root, version, scope string) error {
	// Explicitly reject a second or stale 32-bit install. HKCU\Software is
	// shared between views, unlike HKLM\Software.
	for _, key := range []string{installKey, uninstallKey} {
		k, err := regKey(registry.LOCAL_MACHINE, key, registry.WOW64_32KEY)
		if k != 0 {
			k.Close()
		}
		if err != nil || k != 0 {
			return errLayout
		}
	}
	records := map[string]registrationRecord{}
	for kind, hive := range map[string]registry.Key{"inno-user": registry.CURRENT_USER, "inno-machine": registry.LOCAL_MACHINE} {
		install, err := regKey(hive, installKey, registry.WOW64_64KEY)
		if err != nil {
			return errLayout
		}
		if install != 0 {
			defer install.Close()
		}
		uninstall, err := regKey(hive, uninstallKey, registry.WOW64_64KEY)
		if err != nil {
			return errLayout
		}
		if uninstall != 0 {
			defer uninstall.Close()
		}
		if install == 0 && uninstall == 0 {
			continue
		}
		if install == 0 || uninstall == 0 {
			return errLayout
		}
		records[kind] = registrationRecord{
			scope: value(install, "Scope"), root: value(install, "Root"), version: value(install, "Version"),
			app: value(uninstall, "Inno Setup: App Path"), location: value(uninstall, "InstallLocation"), display: value(uninstall, "DisplayVersion"),
		}
	}
	return checkRegistration(root, version, scope, records)
}
