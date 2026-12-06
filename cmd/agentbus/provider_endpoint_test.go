package main

import (
	"github.com/staysup/agentbus/harness"
	"testing"
)

func TestOllamaOperatorEndpoint(t *testing.T) {
	p, ok := harness.ProviderOf("ollama")
	if !ok {
		t.Fatal("Ollama is not registered")
	}
	for _, tc := range []struct {
		value, want string
		invalid     bool
	}{
		{"", "http://127.0.0.1:11434", false},
		{"http://host.docker.internal:11434", "http://host.docker.internal:11434", false},
		{"file:///etc/passwd", "", true},
		{"http://user:secret@localhost:11434", "", true},
		{"http://localhost:11434/v1", "", true},
		{"http://localhost:11434?key=secret", "", true},
	} {
		c := config{getenv: func(name string) string {
			if name == p.EndpointEnv {
				return tc.value
			}
			return ""
		}}
		err := c.configureProviderEndpoints()
		if tc.invalid {
			if err == nil {
				t.Errorf("accepted invalid origin %q", tc.value)
			}
			continue
		}
		if err != nil || c.providerURL(p).String() != tc.want {
			t.Errorf("origin %q: %v %v", tc.value, c.providerURL(p), err)
		}
	}
}
