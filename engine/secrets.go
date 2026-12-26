package main

import (
	"encoding/json"
	"sync"
)

// secretStore tiene chiavi e password. Dove finiscono lo decide il sistema:
// Portachiavi su Mac, file cifrato con DPAPI su Windows (vedi platform_*.go).
type secretStore struct {
	mu     sync.Mutex
	dir    string
	loaded bool
	m      map[string]string
}

func (s *secretStore) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.m = map[string]string{}
	if raw, err := secretRead(s.dir); err == nil {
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
	raw, _ := json.Marshal(s.m)
	return secretWrite(s.dir, raw)
}
