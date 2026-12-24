package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Rapport de session : ce qui a été lancé, les vérifications, et ce que SimHub a relevé
// pendant la partie. Un fichier par session dans %APPDATA%\RigStart\sessions.

type SessionApp struct {
	Name   string `json:"name"`
	Status string `json:"status"` // started, running, missing, error
	Detail string `json:"detail,omitempty"`
	Waited int    `json:"waited_s,omitempty"`
	Ready  *bool  `json:"ready,omitempty"` // condition « prêt » remplie (si elle existe)
}

type SimHubSummary struct {
	Reader     string   `json:"reader,omitempty"`      // méthode de lecture du jeu (UDP, mémoire partagée…)
	UDP        bool     `json:"udp,omitempty"`         // lecture en UDP (à activer dans le jeu)
	DeviceLost []string `json:"device_lost,omitempty"` // « 22:41 P2000_Haptic »
	Devices    []string `json:"devices,omitempty"`     // périphériques SimHub connectés (« Simagic Haptic… »)
}

type SessionReport struct {
	ID           string         `json:"id"`
	Game         string         `json:"game"`
	GameID       string         `json:"game_id"`
	Profile      string         `json:"profile,omitempty"`
	StartedAt    int64          `json:"started_at"`
	GameSeenAt   int64          `json:"game_seen_at,omitempty"`
	EndedAt      int64          `json:"ended_at,omitempty"`
	Minutes      int            `json:"minutes,omitempty"`
	Apps         []SessionApp   `json:"apps"`
	Checks       []CheckResult  `json:"checks,omitempty"`
	Launched     bool           `json:"launched"`
	Aborted      string         `json:"aborted,omitempty"`
	Watched      bool           `json:"watched"`
	SimHub       *SimHubSummary `json:"simhub,omitempty"`
	Wind         *bool          `json:"wind_on,omitempty"`
	Warnings     []string       `json:"warnings,omitempty"`
	Summary      string         `json:"summary"`
	ProblemCount int            `json:"problems"`
}

var (
	repMu  sync.Mutex
	curRep *SessionReport
)

func beginReport(g Game, profile string) {
	repMu.Lock()
	defer repMu.Unlock()
	t := now()
	curRep = &SessionReport{ID: t.Format("2006-01-02_15-04-05") + "_" + g.ID, Game: g.Name, GameID: g.ID, Profile: profile, StartedAt: t.Unix()}
}

func withReport(f func(r *SessionReport)) {
	repMu.Lock()
	defer repMu.Unlock()
	if curRep != nil {
		f(curRep)
	}
}

// finishReport complète le rapport (SimHub, vent, résumé), l'enregistre et le renvoie.
func finishReport(c Config, g Game) *SessionReport {
	repMu.Lock()
	r := curRep
	curRep = nil
	repMu.Unlock()
	if r == nil {
		return nil
	}
	end := now()
	if r.EndedAt == 0 {
		r.EndedAt = end.Unix()
	}
	if r.GameSeenAt > 0 {
		r.Minutes = int((r.EndedAt - r.GameSeenAt) / 60)
	}
	if usesSimHub(c, g) {
		r.SimHub = analyzeSimHub(c, time.Unix(r.StartedAt, 0), time.Unix(r.EndedAt, 0).Add(time.Minute))
		if w, err := readWind(c); err == nil {
			on := w.Enabled
			r.Wind = &on
		}
	}
	summarize(r)
	if err := saveReport(r); err != nil {
		log.Printf("Rapport de session : %v", err)
	} else {
		log.Printf("Rapport de session : %s", r.Summary)
	}
	return r
}

func summarize(r *SessionReport) {
	var w []string
	for _, a := range r.Apps {
		switch {
		case a.Status == "missing" || a.Status == "error":
			w = append(w, T("rep_app_fail", a.Name, a.Detail))
		case a.Ready != nil && !*a.Ready:
			w = append(w, T("rep_not_ready", a.Name))
		}
	}
	for _, ch := range r.Checks {
		if !ch.OK {
			w = append(w, ch.Name+" : "+ch.Detail)
		}
	}
	if r.Aborted != "" {
		w = append(w, r.Aborted)
	}
	if r.Launched && r.Watched && r.GameSeenAt == 0 {
		w = append(w, T("rep_game_not_seen", r.Game))
	}
	if s := r.SimHub; s != nil && len(s.DeviceLost) > 0 {
		w = append(w, T("rep_usb_lost", strings.Join(s.DeviceLost, ", ")))
	}
	if r.Wind != nil && !*r.Wind {
		w = append(w, T("rep_wind_off"))
	}
	r.Warnings, r.ProblemCount = w, len(w)
	dur := ""
	if r.Minutes > 0 {
		dur = T("rep_minutes", r.Minutes)
	}
	if len(w) == 0 {
		r.Summary = T("rep_ok", r.Game, dur)
	} else {
		r.Summary = T("rep_warn", r.Game, dur, len(w))
	}
}

func sessionsDir() string { return filepath.Join(configDir(), "sessions") }

func saveReport(r *SessionReport) error {
	if err := os.MkdirAll(sessionsDir(), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(filepath.Join(sessionsDir(), r.ID+".json"), b, 0o644); err != nil {
		return err
	}
	// On garde les 30 dernières sessions.
	files, _ := filepath.Glob(filepath.Join(sessionsDir(), "*.json"))
	sort.Strings(files)
	for len(files) > 30 {
		os.Remove(files[0])
		files = files[1:]
	}
	return nil
}

// listReports renvoie les n dernières sessions, la plus récente d'abord.
func listReports(n int) []SessionReport {
	files, _ := filepath.Glob(filepath.Join(sessionsDir(), "*.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	var out []SessionReport
	for _, f := range files {
		if len(out) >= n {
			break
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var r SessionReport
		if json.Unmarshal(b, &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

var (
	reSHTime   = regexp.MustCompile(`^\x{FEFF}?\[(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})`)
	reSHLost   = regexp.MustCompile(`Error during reading of (.+?) : device lost`)
	reSHStatus = regexp.MustCompile(`Device Status changed : (.+?) : (\w+)`)
)

// analyzeSimHub relit les journaux de SimHub de la période de la session.
func analyzeSimHub(c Config, from, to time.Time) *SimHubSummary {
	files, _ := filepath.Glob(filepath.Join(simhubDir(c), "Logs", "SimHub*.txt"))
	s := &SimHubSummary{}
	status := map[string]string{}
	for _, f := range files {
		if st, err := os.Stat(f); err != nil || st.ModTime().Before(from) {
			continue
		}
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			m := reSHTime.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local)
			if err != nil || t.Before(from) || t.After(to) {
				continue
			}
			if mm := reManager.FindStringSubmatch(line); mm != nil {
				s.Reader = mm[1] + " (" + mm[2] + ")"
				s.UDP = strings.Contains(strings.ToUpper(mm[2]), "UDP")
			}
			if mm := reSHLost.FindStringSubmatch(line); mm != nil {
				s.DeviceLost = appendOnce(s.DeviceLost, fmt.Sprintf("%s %s", t.Format("15:04"), mm[1]))
			}
			if mm := reSHStatus.FindStringSubmatch(line); mm != nil {
				status[mm[1]] = mm[2]
			}
		}
		fh.Close()
	}
	for name, st := range status {
		if st == "Connected" {
			s.Devices = append(s.Devices, name)
		}
	}
	sort.Strings(s.Devices)
	return s
}

func appendOnce(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}
