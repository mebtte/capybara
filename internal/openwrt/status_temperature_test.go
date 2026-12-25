package openwrt

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStatusTemperatureDiscovery(t *testing.T) {
	sys := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		path := filepath.Join(sys, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		t.Helper()
		path := filepath.Join(sys, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(sys, target), path); err != nil {
			t.Fatal(err)
		}
	}
	write("firmware/devicetree/base/compatible", "glinet,gl-mt6000\x00mediatek,mt7986a\x00")
	write("class/thermal/thermal_zone0/type", "cpu-thermal\n")
	write("class/thermal/thermal_zone0/temp", "51250\n")
	write("devices/virtual/thermal/thermal_zone0/hwmon/hwmon2/name", "cpu_thermal\n")
	write("devices/virtual/thermal/thermal_zone0/hwmon/hwmon2/temp1_input", "51250\n")
	link("class/hwmon/hwmon2", "devices/virtual/thermal/thermal_zone0/hwmon/hwmon2")
	write("devices/wifi/phy0/hwmon/hwmon9/name", "mt7915_phy0\n")
	write("devices/wifi/phy0/hwmon/hwmon9/temp1_input", "0\n")
	write("devices/wifi/phy0/hwmon/hwmon9/temp2_input", "invalid\n")
	link("class/hwmon/hwmon9", "devices/wifi/phy0/hwmon/hwmon9")

	got := readTemperatures(t.Context(), sys)
	if len(got) != 2 || got[0].Name != "SoC" || got[0].Celsius != 51.25 ||
		got[1].Name != "WiFi 2.4 GHz" || got[1].Celsius != 0 {
		t.Fatalf("unexpected sensors: %+v", got)
	}
	if err := os.Rename(filepath.Join(sys, "class/hwmon/hwmon9"), filepath.Join(sys, "class/hwmon/hwmon1")); err != nil {
		t.Fatal(err)
	}
	if updated := readTemperatures(t.Context(), sys); !reflect.DeepEqual(got, updated) {
		t.Fatalf("device IDs changed: %+v", updated)
	}
	if none := readTemperatures(t.Context(), t.TempDir()); len(none) != 0 {
		t.Fatal(none)
	}
}
