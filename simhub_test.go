//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleWind = "{\r\n  \"LastGameProfiles\": {\r\n    \"automobilista2\": \"p2\"\r\n  },\r\n  \"activeProfileId\": \"p2\",\r\n  \"OutputSettings\": {\r\n    \"ArduinoOutput\": {\r\n      \"IsEnabled\": true\r\n    }\r\n  },\r\n  \"IsEnabled\": false,\r\n  \"Profiles\": [\r\n    {\r\n      \"Name\": \"Default profile\",\r\n      \"ProfileId\": \"p1\",\r\n      \"GameCode\": null,\r\n      \"StaticWindSettings\": {\"IsEnabled\": true, \"Gain\": 53},\r\n      \"DynamicWindSettings\": {\"IsEnabled\": true}\r\n    },\r\n    {\r\n      \"Name\": \"AMS2 QL v1\",\r\n      \"ProfileId\": \"p2\",\r\n      \"GameCode\": \"automobilista2\",\r\n      \"StaticWindSettings\": {\"IsEnabled\": true, \"Gain\": 20},\r\n      \"DynamicWindSettings\": {\"IsEnabled\": false}\r\n    }\r\n  ]\r\n}"

func TestWind(t *testing.T) {
	f := setup(t)
	dir := t.TempDir()
	t.Setenv("RIGSTART_SIMHUB", dir)
	c := defaultConfig()
	c.Apps = nil // pas de SimHub configuré : RIGSTART_SIMHUB est utilisé
	wf := filepath.Join(dir, "PluginsData", "Common", "WindSettings.json")
	os.MkdirAll(filepath.Dir(wf), 0o755)
	os.WriteFile(wf, []byte(sampleWind), 0o644)

	st, err := readWind(c)
	if err != nil {
		t.Fatal(err)
	}
	if st.Enabled || st.ActiveProfile != "AMS2 QL v1" || len(st.Profiles) != 2 || st.Profiles[1].SpeedWind || st.Profiles[1].RestGain != 20 {
		t.Fatalf("lecture : %+v", st)
	}
	backup, err := setWindEnabled(c, true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(wf)
	want := strings.Replace(sampleWind, "\"IsEnabled\": false,", "\"IsEnabled\": true,", 1)
	if string(b) != want {
		t.Fatalf("seul l'interrupteur général doit changer :\n%s", b)
	}
	if old, _ := os.ReadFile(backup); string(old) != sampleWind {
		t.Fatal("sauvegarde incorrecte")
	}
	if st, _ := readWind(c); !st.Enabled {
		t.Fatal("le vent devrait être activé")
	}
	// SimHub ouvert : refus (il écraserait la modification).
	f.running["simhubwpf.exe"] = true
	if _, err := setWindEnabled(c, false); err == nil {
		t.Fatal("SimHub ouvert : erreur attendue")
	}
}
