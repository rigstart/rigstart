package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Réglages ShakeIt Wind de SimHub (PluginsData\Common\WindSettings.json).
// RigStart lit ce fichier, et ne le modifie que SimHub fermé, après une copie de sauvegarde.

const simhubProcess = "SimHubWPF.exe"

// simhubDir trouve le dossier de SimHub : celui du logiciel SimHub configuré dans RigStart,
// sinon RIGSTART_SIMHUB, sinon l'emplacement d'installation par défaut.
func simhubDir(c Config) string {
	for _, a := range c.Apps {
		if strings.EqualFold(a.Process, simhubProcess) || strings.EqualFold(filepath.Base(a.Path), simhubProcess) {
			if a.Path != "" {
				return filepath.Dir(a.Path)
			}
		}
	}
	if d := os.Getenv("RIGSTART_SIMHUB"); d != "" {
		return d
	}
	base := os.Getenv("ProgramFiles(x86)")
	if base == "" {
		base = `C:\Program Files (x86)`
	}
	return filepath.Join(base, "SimHub")
}

func windFile(c Config) string {
	return filepath.Join(simhubDir(c), "PluginsData", "Common", "WindSettings.json")
}

type windProfile struct {
	Name      string `json:"name"`
	Game      string `json:"game,omitempty"`
	Active    bool   `json:"active,omitempty"`
	RestWind  bool   `json:"rest_wind"`
	SpeedWind bool   `json:"speed_wind"`
	RestGain  int    `json:"rest_wind_power"`
}

type windStatus struct {
	Enabled       bool          `json:"enabled"`
	ActiveProfile string        `json:"active_profile"`
	CurrentGame   string        `json:"current_game,omitempty"`
	SimHubRunning bool          `json:"simhub_running"`
	Profiles      []windProfile `json:"profiles"`
	File          string        `json:"file"`
}

func readWind(c Config) (windStatus, error) {
	f := windFile(c)
	b, err := os.ReadFile(f)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return windStatus{}, TE("wind_missing", f)
		}
		return windStatus{}, err
	}
	var raw struct {
		IsEnabled          bool   `json:"IsEnabled"`
		ActiveProfileID    string `json:"activeProfileId"`
		CurrentProfileGame struct {
			CurrentGame string `json:"CurrentGame"`
		} `json:"CurrentProfileGame"`
		Profiles []struct {
			Name       string  `json:"Name"`
			ProfileID  string  `json:"ProfileId"`
			GameCode   *string `json:"GameCode"`
			StaticWind struct {
				IsEnabled bool    `json:"IsEnabled"`
				Gain      float64 `json:"Gain"`
			} `json:"StaticWindSettings"`
			DynamicWind struct {
				IsEnabled bool `json:"IsEnabled"`
			} `json:"DynamicWindSettings"`
		} `json:"Profiles"`
	}
	if err := json.Unmarshal(trimBOM(b), &raw); err != nil {
		return windStatus{}, TE("wind_bad", err)
	}
	s := windStatus{Enabled: raw.IsEnabled, CurrentGame: raw.CurrentProfileGame.CurrentGame, File: f}
	for _, p := range raw.Profiles {
		wp := windProfile{Name: p.Name, RestWind: p.StaticWind.IsEnabled, SpeedWind: p.DynamicWind.IsEnabled, RestGain: int(p.StaticWind.Gain)}
		if p.GameCode != nil {
			wp.Game = *p.GameCode
		}
		if p.ProfileID == raw.ActiveProfileID {
			wp.Active, s.ActiveProfile = true, p.Name
		}
		s.Profiles = append(s.Profiles, wp)
	}
	if running, err := sysImpl.Running(); err == nil {
		s.SimHubRunning = isRunning(running, simhubProcess)
	}
	return s, nil
}

func trimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

// setWindEnabled change l'interrupteur général de ShakeIt Wind. Seule la valeur
// « IsEnabled » du premier niveau est remplacée : le reste du fichier est gardé tel quel.
// Renvoie le chemin de la copie de sauvegarde.
func setWindEnabled(c Config, on bool) (string, error) {
	if running, err := sysImpl.Running(); err == nil && isRunning(running, simhubProcess) {
		return "", TE("wind_running")
	}
	f := windFile(c)
	b, err := os.ReadFile(f)
	if err != nil {
		return "", err
	}
	start, end, err := topLevelValue(b, "IsEnabled")
	if err != nil {
		return "", TE("wind_bad", err)
	}
	backup := fmt.Sprintf("%s.rigstart-%d.bak", f, time.Now().Unix())
	if err := os.WriteFile(backup, b, 0o644); err != nil {
		return "", err
	}
	out := append(append(append([]byte{}, b[:start]...), []byte(fmt.Sprint(on))...), b[end:]...)
	if err := os.WriteFile(f, out, 0o644); err != nil {
		return "", err
	}
	return backup, nil
}

// topLevelValue renvoie la position (début, fin) de la valeur d'une clé du premier niveau.
func topLevelValue(b []byte, key string) (int, int, error) {
	dec := json.NewDecoder(strings.NewReader(string(trimBOM(b))))
	shift := len(b) - len(trimBOM(b))
	depth := 0
	expectKey := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return 0, 0, fmt.Errorf("%s introuvable", key)
		}
		switch t := tok.(type) {
		case json.Delim:
			if t == '{' || t == '[' {
				depth++
				expectKey = t == '{' && depth == 1
			} else {
				depth--
				expectKey = depth == 1
			}
			continue
		case string:
			if depth == 1 && expectKey && t == key {
				afterKey := int(dec.InputOffset())
				if _, err := dec.Token(); err != nil {
					return 0, 0, err
				}
				valEnd := int(dec.InputOffset())
				seg := string(trimBOM(b)[afterKey:valEnd])
				i := strings.IndexAny(seg, "tfn") // true / false / null
				if i < 0 {
					return 0, 0, fmt.Errorf("%s n'est pas un booléen", key)
				}
				return shift + afterKey + i, shift + valEnd, nil
			}
		}
		if depth == 1 {
			// au premier niveau, les jetons alternent clé puis valeur
			expectKey = !expectKey
		}
	}
}
