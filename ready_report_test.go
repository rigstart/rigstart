//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock fait avancer l'heure de RigStart à chaque pause simulée.
func fakeClock(t *testing.T, start time.Time, onSleep func()) {
	var mu sync.Mutex
	cur := start
	now = func() time.Time { mu.Lock(); defer mu.Unlock(); return cur }
	sleep = func(d time.Duration) {
		mu.Lock()
		cur = cur.Add(d)
		mu.Unlock()
		if onSleep != nil {
			onSleep()
		}
	}
}

func TestWaitReadyDevice(t *testing.T) {
	setup(t)
	fakeDevices = nil
	n := 0
	fakeClock(t, time.Date(2026, 12, 24, 20, 0, 0, 0, time.Local), func() {
		n++
		if n == 3 { // le casque apparaît après 6 s
			fakeDevices = []string{"Haut-parleurs (Pimax AirLink)"}
		}
	})
	ok, waited := waitReady(App{Name: "SteamVR", WaitFor: "pimax airlink", WaitTimeout: 30})
	if !ok || waited != 6*time.Second {
		t.Fatalf("attente : %v %v", ok, waited)
	}
	fakeDevices = nil
	ok, waited = waitReady(App{Name: "SteamVR", WaitFor: "Pimax AirLink", WaitTimeout: 10})
	if ok || waited < 10*time.Second {
		t.Fatalf("délai dépassé attendu : %v %v", ok, waited)
	}
}

func TestLaunchWaitsChecksAndReport(t *testing.T) {
	f := setup(t)
	shDir := t.TempDir()
	t.Setenv("RIGSTART_SIMHUB", "")
	start := time.Date(2026, 12, 24, 21, 0, 0, 0, time.Local)
	c := defaultConfig()
	for i := range c.Apps {
		if c.Apps[i].ID == "simhub" {
			c.Apps[i].Path = filepath.Join(shDir, "SimHubWPF.exe")
		}
		if c.Apps[i].ID == "pimax" {
			c.Apps[i].WaitFor = "Pimax AirLink"
			c.Apps[i].WaitTimeout = 20
		}
	}
	c.Settings.Checks = []Check{{Name: "Pédales haptiques", Device: "P2000"}, {Name: "Base", Device: "MOZA R9"}}
	// Journal SimHub : lecture UDP, puis une coupure USB pendant la partie.
	os.MkdirAll(filepath.Join(shDir, "Logs"), 0o755)
	logTxt := "\ufeff[2026-12-24 21:00:05,1] INFO - Creating Automobilista 2 game manager (PCarsSharedMemory.PC2UDP.Automobilista2UDPPManager)\n" +
		"[2026-12-24 21:00:06,2] INFO - Device Status changed : Simagic Haptic Pedals Reactor : Connected\n" +
		"[2026-12-24 21:12:00,3] ERROR - JoystickManager : Error during reading of P2000_Haptic : device lost.\n" +
		"[2026-12-24 19:00:00,3] ERROR - JoystickManager : Error during reading of Ancien : device lost.\n"
	os.WriteFile(filepath.Join(shDir, "Logs", "SimHub.txt"), []byte(logTxt), 0o644)
	os.Chtimes(filepath.Join(shDir, "Logs", "SimHub.txt"), start.Add(time.Hour), start.Add(time.Hour))
	os.MkdirAll(filepath.Join(shDir, "PluginsData", "Common"), 0o755)
	os.WriteFile(filepath.Join(shDir, "PluginsData", "Common", "WindSettings.json"), []byte(`{"IsEnabled": false, "Profiles": []}`), 0o644)

	g, _ := c.game("ams2")
	fakeDevices = []string{"MOZA R9 Base (Périphérique série USB)"} // pas encore de casque ni de P2000
	steps := 0
	fakeClock(t, start, func() {
		steps++
		if steps == 2 {
			fakeDevices = append(fakeDevices, "Haut-parleurs (Pimax AirLink)")
		}
		// le jeu tourne quelques minutes puis se ferme
		if steps == 20 {
			f.mu.Lock()
			f.running[strings.ToLower(g.Process)] = true
			f.mu.Unlock()
		}
		if steps == 200 {
			f.mu.Lock()
			delete(f.running, strings.ToLower(g.Process))
			f.mu.Unlock()
		}
	})
	if err := launchGameProfile(c, "ams2", ""); err != nil {
		t.Fatal(err)
	}
	maybeWatch(c, "ams2")
	reps := listReports(5)
	if len(reps) != 1 {
		t.Fatalf("%d rapport(s)", len(reps))
	}
	r := reps[0]
	if r.Apps[0].Ready == nil || !*r.Apps[0].Ready {
		t.Errorf("Pimax devait être prêt : %+v", r.Apps[0])
	}
	if len(r.Checks) != 3 || r.Checks[0].OK || !r.Checks[1].OK || r.Checks[2].Name != "SimHub" {
		t.Errorf("vérifications : %+v", r.Checks)
	}
	if r.SimHub == nil || !r.SimHub.UDP || len(r.SimHub.DeviceLost) != 1 || !strings.Contains(r.SimHub.DeviceLost[0], "P2000_Haptic") {
		t.Errorf("SimHub : %+v", r.SimHub)
	}
	if r.Wind == nil || *r.Wind || r.Minutes == 0 || r.ProblemCount != 4 {
		t.Errorf("rapport : vent %v, %d min, %d problèmes %v", r.Wind, r.Minutes, r.ProblemCount, r.Warnings)
	}
	t.Log(r.Summary, r.Warnings)

	// Arrêt sur échec : le jeu n'est pas lancé.
	c.Settings.StopOnCheckFail = true
	f.Calls = nil
	if err := launchGameProfile(c, "ams2", ""); err == nil {
		t.Fatal("lancement annulé attendu")
	}
	for _, call := range f.Calls {
		if strings.HasPrefix(call, "url steam://") {
			t.Fatal("le jeu ne doit pas être lancé")
		}
	}
}
