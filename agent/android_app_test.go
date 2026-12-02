package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

func TestAndroidAppUploadsInstallsAndLaunchesWithoutManualIdentifiers(t *testing.T) {
	tool, tc := androidFixture(t)
	t.Setenv("ARTEX_ANDROID_SOURCE", `<hierarchy><node package="org.example.fixture"/></hierarchy>`)
	apk := androidAPK(t)
	result, report := androidCall(t, tool, tc, map[string]any{"mode": "app", "package_file": apk})
	if result.IsError || report["state"] != "observed" {
		t.Fatalf("uploaded APK must reach a real workflow: %s", result.Flatten())
	}
	if report["serial"] != "emulator-5554" || report["package_id"] != "org.example.fixture" || report["installation"] != "installed" {
		t.Fatalf("device/package/installation must be resolved: %v", report)
	}
	raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	argv := string(raw)
	install, launch, source, screenshot := strings.Index(argv, `"install"`), strings.Index(argv, `"start"`), strings.Index(argv, `"uiautomator"`), strings.Index(argv, `"screencap"`)
	if install < 0 || launch <= install || source <= launch || screenshot <= source || !strings.Contains(argv, "org.example.fixture/org.example.fixture.MainActivity") {
		t.Fatalf("missing ordered install/launch/page/screenshot: %s", argv)
	}
	for _, forbidden := range []string{`"-r"`, `"uninstall"`, `"clear"`, `"settings"`, `"reverse"`} {
		if strings.Contains(argv, forbidden) {
			t.Fatalf("unsafe automatic command: %s", argv)
		}
	}
	if report["capture_complete"] != false || report["identity_verified"] != false {
		t.Fatalf("page capture is not network or identity verification: %v", report)
	}
}

func TestAndroidAppStopsBeforeInstallationWhenBindingIsUncertain(t *testing.T) {
	for _, tcse := range []struct{ name, env, value string }{
		{"multiple", "ARTEX_ANDROID_DEVICES", "List of devices attached\none device\ntwo device\n"},
		{"unauthorized", "ARTEX_ANDROID_DEVICES", "List of devices attached\nlocked unauthorized\n"},
		{"offline", "ARTEX_ANDROID_DEVICES", "List of devices attached\none offline\n"},
		{"no-launcher", "ARTEX_ANDROID_BADGING", "package: name='org.example.fixture'\n"},
		{"bad-package", "ARTEX_ANDROID_BADGING", "package: name='bad;command'\nlaunchable-activity: name='.MainActivity'\n"},
		{"bad-launcher", "ARTEX_ANDROID_BADGING", "package: name='org.example.fixture'\nlaunchable-activity: name='bad;command'\n"},
	} {
		t.Run(tcse.name, func(t *testing.T) {
			tool, tc := androidFixture(t)
			t.Setenv(tcse.env, tcse.value)
			result, _ := androidCall(t, tool, tc, map[string]any{"mode": "app", "package_file": androidAPK(t)})
			if !result.IsError || strings.Contains(result.Flatten(), "mode 必须") {
				t.Fatalf("binding must fail for a specific device/APK reason: %s", result.Flatten())
			}
			raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
			if strings.Contains(string(raw), `"install"`) || strings.Contains(string(raw), `"start"`) {
				t.Fatalf("binding failure touched the device: %s", raw)
			}
		})
	}
}

func TestAndroidAppExistingApplicationRequiresExactAPKMatch(t *testing.T) {
	for _, same := range []bool{true, false} {
		name := "different"
		if same {
			name = "identical"
		}
		t.Run(name, func(t *testing.T) {
			tool, tc := androidFixture(t)
			t.Setenv("ARTEX_ANDROID_SOURCE", `<hierarchy><node package="org.example.fixture"/></hierarchy>`)
			apk := androidAPK(t)
			raw, _ := os.ReadFile(apk)
			digest := sha256.Sum256(raw)
			hash := hex.EncodeToString(digest[:])
			if !same {
				hash = strings.Repeat("0", 64)
			}
			t.Setenv("ARTEX_ANDROID_INSTALLED", "1")
			t.Setenv("ARTEX_ANDROID_INSTALLED_HASH", hash)
			result, report := androidCall(t, tool, tc, map[string]any{"mode": "app", "package_file": apk})
			if strings.Contains(result.Flatten(), "mode 必须") || result.IsError == same {
				t.Fatalf("same=%v: %s", same, result.Flatten())
			}
			argv, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
			if strings.Contains(string(argv), `"install"`) {
				t.Fatalf("must not replace existing application: %s", argv)
			}
			if same && report["installation"] != "reused-identical" {
				t.Fatalf("must record reuse: %v", report)
			}
			if !same && strings.Contains(string(argv), `"start"`) {
				t.Fatalf("must not test a different version: %s", argv)
			}
		})
	}
}

func TestAndroidAppExplicitSerialNeverFallsBackToAnotherDevice(t *testing.T) {
	tool, tc := androidFixture(t)
	result, _ := androidCall(t, tool, tc, map[string]any{"mode": "app", "package_file": androidAPK(t), "serial": "missing-device"})
	if !result.IsError || strings.Contains(result.Flatten(), "mode 必须") {
		t.Fatal("missing selected device must fail after device binding")
	}
	raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if strings.Contains(string(raw), `"install"`) || strings.Contains(string(raw), `"start"`) {
		t.Fatalf("must not select another device: %s", raw)
	}
}

func TestAndroidAppRejectsAViewOutsideTheTarget(t *testing.T) {
	tool, tc := androidFixture(t)
	t.Setenv("ARTEX_ANDROID_SOURCE", `<hierarchy><node package="com.other.app"/></hierarchy>`)
	result, _ := androidCall(t, tool, tc, map[string]any{"mode": "app", "package_file": androidAPK(t)})
	if !result.IsError || strings.Contains(result.Flatten(), "mode 必须") {
		t.Fatal("a page from another app is not target coverage")
	}
}
