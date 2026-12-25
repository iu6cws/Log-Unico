package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// Le password stanno nel Portachiavi di macOS, mai su file.
const kcService = "it.iu6cws.LogUnico"

type secretStore struct {
	mu     sync.Mutex
	loaded bool
	m      map[string]string
}

func (s *secretStore) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.m = map[string]string{}
	if runtime.GOOS != "darwin" {
		return
	}
	b, err := exec.Command("/usr/bin/security", "find-generic-password", "-s", kcService, "-a", "secrets", "-w").Output()
	if err != nil {
		return
	}
	if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b))); err == nil {
		json.Unmarshal(raw, &s.m)
	}
}

func (s *secretStore) get(k string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return s.m[k]
}

func (s *secretStore) set(kv map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	for k, v := range kv {
		if v == "" {
			delete(s.m, k)
		} else {
			s.m[k] = v
		}
	}
	if runtime.GOOS != "darwin" {
		return nil
	}
	raw, _ := json.Marshal(s.m)
	// Comando passato da stdin: la password non compare nell'elenco dei processi.
	cmd := exec.Command("/usr/bin/security", "-i")
	cmd.Stdin = strings.NewReader("add-generic-password -U -s " + kcService + " -a secrets -w " + base64.StdEncoding.EncodeToString(raw) + "\n")
	if err := cmd.Run(); err != nil {
		return errors.New("non riesco a scrivere nel Portachiavi")
	}
	return nil
}
