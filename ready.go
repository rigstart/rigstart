package main

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// listDevices renvoie le nom des périphériques présents dans Windows (remplaçable dans les tests).
var listDevices = platformDevices

// waitIsProcess : une condition « prêt » finissant par .exe désigne un processus, sinon un périphérique.
func waitIsProcess(w string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(w)), ".exe")
}

// deviceMatch cherche un périphérique dont le nom contient le texte (sans tenir compte de la casse).
func deviceMatch(devs []string, want string) (string, bool) {
	w := strings.ToLower(strings.TrimSpace(want))
	if w == "" {
		return "", false
	}
	for _, d := range devs {
		if strings.Contains(strings.ToLower(d), w) {
			return d, true
		}
	}
	return "", false
}

// isReady dit si la condition « prêt » d'un logiciel est remplie.
func isReady(w string) bool {
	if waitIsProcess(w) {
		r, err := sysImpl.Running()
		return err == nil && isRunning(r, strings.TrimSpace(w))
	}
	devs, err := listDevices()
	if err != nil {
		return false
	}
	_, ok := deviceMatch(devs, w)
	return ok
}

// waitReady attend qu'un logiciel soit prêt (son périphérique apparu ou son processus lancé).
// Renvoie true si c'est le cas avant la fin du délai, et le temps attendu.
func waitReady(a App) (bool, time.Duration) {
	if strings.TrimSpace(a.WaitFor) == "" {
		return true, 0
	}
	limit := waitLimit(a)
	start := now()
	if isReady(a.WaitFor) {
		return true, 0
	}
	setStep("%s", T("wait_for", a.Name, a.WaitFor))
	for now().Sub(start) < time.Duration(limit)*time.Second {
		sleep(2 * time.Second)
		if isReady(a.WaitFor) {
			waited := now().Sub(start)
			setStep("%s", T("wait_ok", a.WaitFor, int(waited.Seconds())))
			return true, waited
		}
	}
	setStep("⚠ %s", T("wait_timeout", a.Name, a.WaitFor, limit))
	return false, now().Sub(start)
}

func waitLimit(a App) int {
	if a.WaitTimeout <= 0 {
		return 60
	}
	return a.WaitTimeout
}

// now est remplaçable dans les tests (avec sleep, pour simuler le temps qui passe).
var now = time.Now

type CheckResult struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// runChecks fait les vérifications avant le jeu : périphériques attendus et mode de lecture de SimHub.
func runChecks(c Config, g Game, profileID string) []CheckResult {
	var out []CheckResult
	var devs []string
	var devErr error
	loaded := false
	for _, ch := range c.Settings.Checks {
		if len(ch.Profiles) > 0 && !contains(ch.Profiles, profileID) {
			continue
		}
		if !loaded {
			devs, devErr = listDevices()
			loaded = true
		}
		r := CheckResult{Name: ch.Name}
		if devErr != nil {
			r.Detail = devErr.Error()
		} else if d, ok := deviceMatch(devs, ch.Device); ok {
			r.OK, r.Detail = true, d
		} else {
			r.Detail = T("check_missing", ch.Device)
		}
		if r.OK {
			setStep("%s", T("check_ok", ch.Name))
		} else {
			setStep("⚠ %s", T("check_fail", ch.Name, r.Detail))
		}
		out = append(out, r)
	}
	if !c.Settings.NoSimHubCheck && usesSimHub(c, g) {
		if game, mgr, ok := simhubReader(c); ok && strings.Contains(strings.ToUpper(mgr), "UDP") {
			r := CheckResult{Name: "SimHub", Detail: T("simhub_udp", game)}
			setStep("⚠ %s", r.Detail)
			out = append(out, r)
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func usesSimHub(c Config, g Game) bool {
	for _, id := range g.Apps {
		if a, ok := c.app(id); ok && (strings.EqualFold(a.Process, simhubProcess) || strings.EqualFold(filepath.Base(a.Path), simhubProcess)) {
			return true
		}
	}
	return false
}

var reManager = regexp.MustCompile(`Creating (.+?) game manager \(([^)]*)\)`)

// simhubReader lit dans le journal de SimHub le jeu suivi et la méthode de lecture
// (ex. « Automobilista 2 », « ...PC2UDP.Automobilista2UDPPManager »).
func simhubReader(c Config) (game, manager string, ok bool) {
	f, err := os.Open(filepath.Join(simhubDir(c), "Logs", "SimHub.txt"))
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if m := reManager.FindStringSubmatch(sc.Text()); m != nil {
			game, manager, ok = m[1], m[2], true
		}
	}
	return
}
