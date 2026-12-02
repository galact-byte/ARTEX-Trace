package agent

import (
	"strings"
	"testing"
)

func TestAndroidAppMuMuBindsOnlyAnUnambiguousRunningLoopbackInstance(t *testing.T) {
	for _, tc := range []struct {
		name, raw, selected, want string
		fail                      bool
	}{
		{"one", `{"0":{"error_code":0,"is_android_started":false},"1":{"error_code":0,"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":16416}}`, "", "127.0.0.1:16416", false},
		{"multiple", `{"0":{"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":16384},"1":{"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":16416}}`, "", "", true},
		{"explicit", `{"0":{"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":16384},"1":{"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":16416}}`, "127.0.0.1:16416", "127.0.0.1:16416", false},
		{"not-selected", `{"1":{"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":16416}}`, "127.0.0.1:16384", "", true},
		{"remote", `{"1":{"is_android_started":true,"adb_host_ip":"192.168.1.9","adb_port":16416}}`, "", "", true},
		{"invalid-port", `{"1":{"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":65536}}`, "", "", true},
		{"stopped", `{"1":{"is_android_started":false,"adb_host_ip":"127.0.0.1","adb_port":16416}}`, "", "", true},
		{"error", `{"1":{"error_code":1,"is_android_started":true,"adb_host_ip":"127.0.0.1","adb_port":16416}}`, "", "", true},
		{"invalid-json", `not json`, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := runningMuMuEndpoint([]byte(tc.raw), tc.selected)
			if (err != nil) != tc.fail || got != tc.want {
				t.Fatalf("endpoint=%q error=%v", got, err)
			}
		})
	}
}

func TestAndroidAppDeviceParserKeepsUnauthorizedAndOfflineVisible(t *testing.T) {
	online, seen := androidOnlineDevices([]byte("List of devices attached\nlocked unauthorized\none offline\n"))
	if len(online) != 0 || !seen {
		t.Fatal("must not silently connect another emulator when current device is unauthorized or offline")
	}
	online, seen = androidOnlineDevices([]byte("List of devices attached\n\n"))
	if len(online) != 0 || seen {
		t.Fatal("empty device inventory not recognized")
	}
	online, seen = androidOnlineDevices([]byte("List of devices attached\nemulator-5554 device model:fixture\n"))
	if !seen || strings.Join(online, ",") != "emulator-5554" {
		t.Fatal("online inventory lost")
	}
}
