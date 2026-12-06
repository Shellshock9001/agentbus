package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// runConfig is the run's OpenCode config of env, decoded.
func runConfig(t *testing.T, env []string) map[string]any {
	t.Helper()
	v := envValue(env, opencodeConfigEnv)
	var cfg map[string]any
	if err := json.Unmarshal([]byte(v), &cfg); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", opencodeConfigEnv, err, v)
	}
	return cfg
}

// On OpenRouter, opencode gets a provider of the run's own at the service,
// reading the key from the named variable itself, with the title agent off.
// The key is in no argument and not in the config.
func TestOpencodeWireOpenRouter(t *testing.T) {
	h, ok := Get("opencode")
	if !ok {
		t.Fatal("opencode is not registered")
	}
	env, args := h.WireOpenRouter(OpenRouterWire{Base: "http://127.0.0.1:7/s/s1/t/t_1/openrouter",
		KeyEnv: "OPENROUTER_API_KEY", Key: "sk-or-secret", Model: "z-ai/glm-5.3-flash"})
	if len(args) != 0 {
		t.Errorf("args %q", args)
	}
	if strings.Contains(strings.Join(env, "\n"), "sk-or-secret") {
		t.Error("the key is in the child's config")
	}
	cfg := runConfig(t, env)
	p := cfg["providers"].(map[string]any)[opencodeProvider].(map[string]any)
	opts := p["settings"].(map[string]any)
	if p["package"] != "aisdk:@ai-sdk/openai-compatible" || opts["baseURL"] != "http://127.0.0.1:7/s/s1/t/t_1/openrouter/v1" ||
		opts["apiKey"] != "{env:OPENROUTER_API_KEY}" {
		t.Errorf("provider %v", p)
	}
	if _, ok := p["models"].(map[string]any)["z-ai/glm-5.3-flash"]; !ok || cfg["model"] != "agentbus_openrouter/z-ai/glm-5.3-flash" {
		t.Errorf("model %v, models %v", cfg["model"], p["models"])
	}
	if title := cfg["agents"].(map[string]any)["title"].(map[string]any); title["disabled"] != true {
		t.Errorf("title agent %v", title)
	}
	if cfg["share"] != "disabled" || cfg["update"] != "disable" {
		t.Errorf("share %v autoupdate %v", cfg["share"], cfg["update"])
	}
}

// The turn's agent is added to the run's config, the wire's provider and
// title setting kept: every command no allow rule names is refused, "*"
// coming first since OpenCode's last matching rule wins.
// A provider is wired as OpenRouter is, as a provider of its own named
// agentbus_<name>, at the service's path for it.
func TestOpencodeWireProvider(t *testing.T) {
	h, _ := Get("opencode")
	for _, p := range Providers {
		if !Offers(h.Info(), p.Name) {
			t.Errorf("opencode does not offer %s", p.Name)
		}
		env, _ := h.WireOpenRouter(OpenRouterWire{Base: "http://127.0.0.1:7/s/s1/t/t_1" + ProviderPrefix(p.Name),
			KeyEnv: "AGENTBUS_PROVIDER_KEY", Key: "abs_stand-in", StandIn: true, Model: p.Models[0], Provider: p.Name, Label: p.Label})
		cfg := runConfig(t, env)
		id := "agentbus_" + p.Name
		pr, ok := cfg["providers"].(map[string]any)[id].(map[string]any)
		if !ok {
			t.Fatalf("%s: provider %v", p.Name, cfg["providers"])
		}
		opts := pr["settings"].(map[string]any)
		if pr["package"] != "aisdk:@ai-sdk/openai-compatible" || pr["name"] != p.Label ||
			opts["baseURL"] != "http://127.0.0.1:7/s/s1/t/t_1/p/"+p.Name+"/v1" || opts["apiKey"] != "{env:AGENTBUS_PROVIDER_KEY}" {
			t.Errorf("%s: provider %v", p.Name, pr)
		}
		if cfg["model"] != id+"/"+p.Models[0] {
			t.Errorf("%s: model %v", p.Name, cfg["model"])
		}
		if strings.Contains(strings.Join(env, "\n"), "abs_stand-in") {
			t.Errorf("%s: the placeholder is in the config", p.Name)
		}
	}
	for _, name := range []string{"claude", "codex", "agy"} {
		h, _ := Get(name)
		for _, p := range Providers {
			if Offers(h.Info(), p.Name) {
				t.Errorf("%s offers %s", name, p.Name)
			}
		}
	}
}

func TestOpencodeTurnEnv(t *testing.T) {
	h, _ := Get("opencode")
	env, _ := h.WireOpenRouter(OpenRouterWire{Base: "http://b/openrouter", KeyEnv: "K_KEY", Model: "m"})
	turn := Turn{Allow: []string{"tool:*", "api:x", "git status", "go test", "rm *", "a,b", "  "},
		Writes: Writes{Edit: []string{"/work"}}}
	set := TurnEnv(h, turn, env)
	if len(set) != 1 || !strings.HasPrefix(set[0], opencodeConfigEnv+"=") {
		t.Fatalf("set %q", set)
	}
	cfg := runConfig(t, set)
	if cfg["model"] != "agentbus_openrouter/m" || cfg["agents"].(map[string]any)["title"] == nil {
		t.Errorf("the wire's config was not kept: %v", cfg)
	}
	ag := cfg["agents"].(map[string]any)[opencodeAgent].(map[string]any)
	if ag["mode"] != "primary" {
		t.Fatalf("agent %v", ag)
	}
	var rules []opencodeRule
	data, _ := json.Marshal(ag["permissions"])
	if err := json.Unmarshal(data, &rules); err != nil {
		t.Fatal(err)
	}
	want := []opencodeRule{{"shell", "*", "deny"}, {"shell", "git status *", "allow"}, {"shell", "go test *", "allow"}, {"edit", "*", "allow"}, {"subagent", "*", "deny"}}
	if !slices.Equal(rules, want) {
		t.Fatalf("rules %+v want %+v", rules, want)
	}
	if _, old := ag["permission"]; old {
		t.Fatal("legacy permission survived")
	}
	if _, old := cfg["provider"]; old {
		t.Fatal("legacy provider survived")
	}
	if _, old := cfg["agent"]; old {
		t.Fatal("legacy agent survived")
	}
}

func TestOpencodeAllowEveryCommand(t *testing.T) {
	rules := opencodePermission(Turn{Allow: []string{"*", "git status"}})
	if rules[0] != (opencodeRule{"shell", "*", "allow"}) {
		t.Fatalf("rules %+v", rules)
	}
}

func TestOpencodeNativeMCP(t *testing.T) {
	h, _ := Get("opencode")
	env, _ := h.WireOpenRouter(OpenRouterWire{Base: "http://b/openrouter", KeyEnv: "K_KEY", Model: "m"})
	cfg := runConfig(t, TurnEnv(h, Turn{Tools: "http://127.0.0.1:7/api/v0/mcp"}, env))
	server := cfg["mcp"].(map[string]any)["servers"].(map[string]any)[ToolServer].(map[string]any)
	if server["type"] != "remote" || server["url"] != "http://127.0.0.1:7/api/v0/mcp" || server["codemode"] != false || server["oauth"] != false || server["protocol"] != "legacy" || server["headers"].(map[string]any)["Authorization"] != "Bearer {env:AGENTBUS_TOKEN}" {
		t.Fatalf("server %v", server)
	}
	cfg = runConfig(t, TurnEnv(h, Turn{}, env))
	if _, ok := cfg["mcp"]; ok {
		t.Fatal("MCP configured without Tools")
	}
}

func TestOpencodeArgs(t *testing.T) {
	h, _ := Get("opencode")
	if got, want := h.Args(Turn{Prompt: "hi", Model: "m"}), []string{"run", "--standalone", "--format", "json", "--agent", "agentbus", "--", "hi"}; !slices.Equal(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
	id := "ses_19a7c2e4f5b6Ab3dE4fG5hI6jK"
	if got, want := h.Args(Turn{Prompt: "-p", ResumeID: id}), []string{"run", "--standalone", "--format", "json", "--agent", "agentbus", "--session", id, "--", "-p"}; !slices.Equal(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
}

// The resume id is the sessionID every --format json line carries.
func TestOpencodeResumeID(t *testing.T) {
	h, _ := Get("opencode")
	id := "ses_19a7c2e4f5b6Ab3dE4fG5hI6jK"
	for _, tc := range []struct {
		line, current, want string
	}{
		{`{"type":"step_start","timestamp":1,"sessionID":"` + id + `","part":{}}`, "", id},
		{`{"type":"text","sessionID":"ses_other"}`, id, id},
		{`{"type":"text","sessionID":"ses_short"}`, "", ""},
		{`{"type":"text","sessionID":"--help"}`, "", ""},
		{`{"sessionID":"` + id + `"}`, "", ""},
		{`not json ` + id, "", ""},
	} {
		if got := h.ResumeID([]byte(tc.line), tc.current); got != tc.want {
			t.Errorf("%s (current %q): %q, want %q", tc.line, tc.current, got, tc.want)
		}
	}
}

// forbid and ask on shell commands refuse the turn: neither can be kept.
// Tool and API rules do not.
func TestOpencodeRefuse(t *testing.T) {
	h, _ := Get("opencode")
	if h.Refuse(Turn{Forbid: []string{"tool:subagent"}, Ask: []string{"api:x"}}) != "" {
		t.Error("a turn with tool and API rules only was refused")
	}
	if !strings.Contains(h.Refuse(Turn{Forbid: []string{"git push"}}), "forbid") {
		t.Error("forbid on a command was not refused")
	}
	if !strings.Contains(h.Refuse(Turn{Ask: []string{"curl"}}), "ask") {
		t.Error("ask on a command was not refused")
	}
}

// A folder is edited only where OpenCode's project is the folder itself: a
// git repository whose root is above it, or a protected file inside it, runs
// the turn without edits.
func TestOpencodeEdit(t *testing.T) {
	h, _ := Get("opencode")
	root := t.TempDir()
	plain := filepath.Join(root, "plain")
	repo := filepath.Join(root, "repo")
	sub := filepath.Join(repo, "sub")
	for _, d := range []string{plain, filepath.Join(repo, ".git"), sub} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		folder, protect, why string
	}{
		{plain, "/elsewhere/policy.toml", ""},
		{repo, "/elsewhere/policy.toml", ""},
		{sub, "/elsewhere/policy.toml", "opencode_repository_above"},
		{plain, filepath.Join(plain, "policy.toml"), "data_folder_inside"},
	} {
		edit, why := h.Edit([]string{tc.folder}, []string{tc.protect})
		if why != tc.why || (why == "") != (len(edit) == 1) {
			t.Errorf("%s: edit %q why %q, want why %q", tc.folder, edit, why, tc.why)
		}
	}
}

// opencode reads its folder's AGENTS.md by itself; a turn's hint has no
// place in it.
func TestOpencodeContext(t *testing.T) {
	h, _ := Get("opencode")
	if !h.Native(nil, "AGENTS.md") || h.Native(nil, "CLAUDE.md") {
		t.Error("Native")
	}
	if h.OwnInstructions(nil, "/f") == "" {
		t.Error("a hint would be given")
	}
	if !h.Info().ToolServer || h.Info().Replay != FormatChatCompletions || !h.Info().ReplayOnOpenRouter ||
		harnessOffers(h, Subscription) || harnessOffers(h, API) || !harnessOffers(h, OpenRouter) {
		t.Errorf("info %+v", h.Info())
	}
}

func harnessOffers(h Harness, kind string) bool { return Offers(h.Info(), kind) }

// With its checks off (a Copy turn) the whole permission map is allow,
// catch-all first, so no tool asks (Copy has no permission rules), and
// subagents stay off on every turn: the last rule that matches wins. In the wall with its checks on (a Sandbox turn) the turn's rules are
// mapped as outside any wall.
func TestOpencodePermissionInTheWall(t *testing.T) {
	for _, c := range []struct {
		turn Turn
		want string
	}{
		{Turn{InWall: true, NoChecks: true}, `[{"action":"*","resource":"*","effect":"allow"},{"action":"subagent","resource":"*","effect":"deny"}]`},
		{Turn{InWall: true, NoChecks: true, Allow: []string{"git status"}, Writes: Writes{Edit: []string{"/x"}}}, `[{"action":"*","resource":"*","effect":"allow"},{"action":"subagent","resource":"*","effect":"deny"}]`},
		{Turn{InWall: true, Allow: []string{"*"}}, `[{"action":"shell","resource":"*","effect":"allow"},{"action":"edit","resource":"*","effect":"deny"},{"action":"subagent","resource":"*","effect":"deny"}]`},
		{Turn{Allow: []string{"*"}}, `[{"action":"shell","resource":"*","effect":"allow"},{"action":"edit","resource":"*","effect":"deny"},{"action":"subagent","resource":"*","effect":"deny"}]`},
	} {
		b, err := json.Marshal(opencodePermission(c.turn))
		if err != nil || string(b) != c.want {
			t.Errorf("%+v: %s %v, want %s", c.turn, b, err, c.want)
		}
	}
}
