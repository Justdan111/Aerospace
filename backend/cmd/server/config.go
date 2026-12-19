package main

import (
	"fmt"
	"strconv"
	"strings"
)

type config struct {
	port       int
	tickHz     int
	scenario   string
	maxClients int
	origins    []string // extra browser origins; native apps need none
	simToken   string   // empty turns the scenario endpoint off
}

// minTokenLen makes guessing hopeless, because wrong guesses are not rate limited.
const minTokenLen = 16

// loadConfig reads the environment through getenv, which tests replace with a
// map. A bad value is an error, never a silent fallback to the default.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{scenario: getenv("SIM_SCENARIO"), simToken: getenv("SIM_TOKEN")}
	if cfg.simToken != "" && len(cfg.simToken) < minTokenLen {
		return config{}, fmt.Errorf("SIM_TOKEN must have at least %d characters", minTokenLen) // never print it
	}
	if cfg.scenario == "" {
		cfg.scenario = "patrol"
	}
	for _, v := range []struct {
		key         string
		dst         *int
		def, lo, hi int
	}{
		{"PORT", &cfg.port, 8080, 1, 65535},
		{"TICK_HZ", &cfg.tickHz, 5, 1, 50},
		{"MAX_CLIENTS", &cfg.maxClients, 50, 1, 10000},
	} {
		*v.dst = v.def
		raw := getenv(v.key)
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < v.lo || n > v.hi {
			return config{}, fmt.Errorf("%s=%q: want a whole number in %d..%d", v.key, raw, v.lo, v.hi)
		}
		*v.dst = n
	}
	for o := range strings.SplitSeq(getenv("ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			cfg.origins = append(cfg.origins, o)
		}
	}
	return cfg, nil
}
