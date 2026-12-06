package harness

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// opencode is OpenCode (opencode-ai), a command-line agent that works with
// many model providers.
//
// The adapter targets OpenCode 2. Its provider, agent, permission and MCP
// configuration uses the native schema, not the V1 normalization layer.
// See https://opencode.ai/docs/config/ and /docs/migrate-v1/.
type opencode struct{}

func (opencode) Info() Info {
	return Info{
		Name:    "opencode",
		Label:   "OpenCode",
		Product: "OpenCode 2 or later",
		// https://opencode.ai/docs/, Install, first tab (curl); read
		// 2026-12-01. The npm package of 1.x is opencode-ai, which is
		// not offered here: Args' --standalone refuses it.
		Install: "curl -fsSL https://opencode.ai/v2/install | bash",
		// No offline sign-in status: OpenCode signs in per model provider,
		// and only its OpenRouter access is offered here, which needs none.
		StatusArgs: nil,
		// Its own subagents are off on every turn, in every
		// mode (his call, 2026-12-02; opencodePermission).
		AlwaysOff: []Off{{Name: "subagents", Kept: true, Note: "OpenCode's own subagents are off, in every mode."}},
		// The run's config is OPENCODE_CONFIG_CONTENT (WireOpenRouter): one
		// set where the service runs could point OpenCode at an endpoint of
		// the person's.
		OwnEndpointEnv: opencodeConfigEnv,
		// Only an OpenRouter key: OpenCode sends it Chat Completions through
		// an @ai-sdk/openai-compatible provider (WireOpenRouter), recorded by
		// adapter/chatcompletions. Its own provider sign-ins (opencode auth)
		// cannot reach the service yet, and it offers no vendor API key.
		// And each provider (Providers), through the same kind of provider
		// of the run's own, at the service's path for it.
		Access: append([]Access{
			{Kind: Subscription, Label: "OpenCode's own login", Disabled: true, Models: []string{}},
			{Kind: OpenRouter, Label: "OpenRouter key", Models: OpenRouterModels, AnyModel: true},
		}, providerAccess()...),
		// Own replay reads Chat Completions (replay.NewChatCompletions): a
		// next turn starts fresh, without --session, and the OpenRouter
		// gateway puts the earlier turn's history in front of each request.
		Replay:             FormatChatCompletions,
		ReplayOnOpenRouter: true,
		// OpenCode keeps its global config in $XDG_CONFIG_HOME/opencode, and
		// its sessions in $XDG_DATA_HOME/opencode (global/index.ts, through
		// xdg-basedir); a session's home unsets the XDG variables, so both
		// fall back under its HOME. No variable of its own moves the config
		// folder (OPENCODE_CONFIG_DIR adds one; it does not replace it).
		ConfigDir:  ".config/opencode",
		ToolServer: true,
	}
}

// Wire is never used: OpenCode offers no subscription access (Info).
func (opencode) Wire(string) (env, args []string) { return nil, nil }

// WireAPI is never used: OpenCode offers no access "api" (Info.APIKey).
func (opencode) WireAPI(APIWire) (env, args []string) { return nil, nil }

// opencodeProvider is the id the turn's provider has in OpenCode's config,
// and so the first half of its model's name (agentbus_openrouter/<model>).
const opencodeProvider = "agentbus_openrouter"

// opencodeAgent is the agent a turn runs as (Args' --agent), defined for the
// run in OPENCODE_CONFIG_CONTENT (TurnEnv).
const opencodeAgent = "agentbus"

// opencodeConfigEnv holds the run's config: OpenCode merges it after the
// person's global and project config files (config/config.ts), so it wins
// over them key by key, and nothing is written to a file.
const opencodeConfigEnv = "OPENCODE_CONFIG_CONTENT"

// WireOpenRouter: a provider of the run's own, at the service's OpenRouter
// path, through OpenCode's bundled @ai-sdk/openai-compatible package, which
// sends POST <baseURL>/chat/completions with stream_options.include_usage on
// (provider/provider.ts sets includeUsage for that package). Its key is
// "{env:<KeyEnv>}": OpenCode replaces that with the variable's value when it
// reads the config (config/variable.ts), so the key is in no argument and no
// file. The title agent is off: OpenCode otherwise asks the same model for a
// session title before the turn (session/prompt.ts, ensureTitle, which
// returns when there is no "title" agent), and that call would read as a
// turn of its own. Sharing and its own updates are off for the run.
//
// opencode run takes its project folder from PWD before its working folder;
// run/ sets PWD to the folder every child starts in.
//
// A provider (w.Provider) is wired the same way, as agentbus_<name>, at its
// own path of the service.
func (opencode) WireOpenRouter(w OpenRouterWire) (env, args []string) {
	id, label := opencodeProvider, "OpenRouter"
	if w.Provider != "" {
		id, label = "agentbus_"+w.Provider, w.Label
	}
	cfg := map[string]any{
		"providers": map[string]any{id: map[string]any{
			"package":  "aisdk:@ai-sdk/openai-compatible",
			"name":     label,
			"settings": map[string]any{"baseURL": w.Base + "/v1", "apiKey": "{env:" + w.KeyEnv + "}"},
			"models":   map[string]any{w.Model: map[string]any{}},
		}},
		"model":  id + "/" + w.Model,
		"agents": map[string]any{"title": map[string]any{"disabled": true}},
		"share":  "disabled",
		"update": "disable",
	}
	b, _ := json.Marshal(cfg)
	return []string{opencodeConfigEnv + "=" + string(b)}, nil
}

// TurnEnv completes the provider configuration with the turn's native V2
// agent permissions and its scoped MCP server, if enabled by AgentBus.
func (opencode) TurnEnv(t Turn, env []string) []string {
	cfg := map[string]any{}
	if v := envValue(env, opencodeConfigEnv); v != "" {
		if json.Unmarshal([]byte(v), &cfg) != nil {
			cfg = map[string]any{}
		}
	}
	agents, _ := cfg["agents"].(map[string]any)
	if agents == nil {
		agents = map[string]any{}
	}
	agents[opencodeAgent] = map[string]any{"mode": "primary", "permissions": opencodePermission(t)}
	cfg["agents"] = agents
	if t.Tools != "" {
		// OpenCode 2 uses Streamable HTTP MCP servers under mcp.servers.
		// Expose AgentBus apps as native tools (not a generated API call).
		// The token is substituted inside OpenCode from the turn environment.
		mcp, _ := cfg["mcp"].(map[string]any)
		if mcp == nil {
			mcp = map[string]any{}
		}
		servers, _ := mcp["servers"].(map[string]any)
		if servers == nil {
			servers = map[string]any{}
		}
		servers[ToolServer] = map[string]any{
			"type": "remote", "url": t.Tools, "oauth": false, "codemode": false,
			"protocol": "legacy", "headers": map[string]string{"Authorization": "Bearer {env:AGENTBUS_TOKEN}"},
		}
		mcp["servers"] = servers
		cfg["mcp"] = mcp
	}
	b, _ := json.Marshal(cfg)
	return []string{opencodeConfigEnv + "=" + string(b)}
}

// OpenCode 2 consumes ordered permission rules directly. AgentBus owns
// delegation, so the harness's independent subagent runner remains disabled.
// Preserve the existing Copy/Sandbox policy without a legacy rule serializer.
type opencodeRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

func opencodePermission(t Turn) []opencodeRule {
	if t.NoChecks {
		return []opencodeRule{{"*", "*", "allow"}, {"subagent", "*", "deny"}}
	}
	shell := "deny"
	var allows []opencodeRule
	seen := map[string]bool{}
	for _, command := range t.Allow {
		command = strings.TrimSpace(command)
		if command == "*" {
			shell = "allow"
			continue
		}
		if command == "" || strings.HasPrefix(command, "tool:") || strings.HasPrefix(command, "api:") || !ruleSafe(command) || seen[command] {
			continue
		}
		seen[command] = true
		allows = append(allows, opencodeRule{"shell", command + " *", "allow"})
	}
	rules := append([]opencodeRule{{"shell", "*", shell}}, allows...)
	edit := "deny"
	if len(t.Writes.Edit) > 0 {
		edit = "allow"
	}
	return append(rules, opencodeRule{"edit", "*", edit}, opencodeRule{"subagent", "*", "deny"})
}

// Refuse: the gateway's guard does not read the Chat Completions format, so
// forbid and ask could only be OpenCode's own rules, which a command in
// another shape passes, and opencode run has no person to ask. Tool and API
// rules are checked elsewhere (control and tool gate).
func (opencode) Refuse(t Turn) string {
	hasShellRules := func(list []string) bool {
		for _, r := range list {
			f := strings.Fields(r)
			if len(f) > 0 && !strings.HasPrefix(f[0], "tool:") && !strings.HasPrefix(f[0], "api:") {
				return true
			}
		}
		return false
	}
	if hasShellRules(t.Forbid) {
		return "forbid in the Sandbox tab (Settings > Sandbox) is not enforced for opencode yet; remove it, or use claude or codex"
	}
	if hasShellRules(t.Ask) {
		return "ask in the Sandbox tab (Settings > Sandbox) is not enforced for opencode yet; remove it, or use claude or codex"
	}
	return ""
}

// Edit: OpenCode lets its edit tools change any file of its project, which is
// its folder or, in a git repository, the repository's root (project/
// instance-context.ts, containsPath): a folder below a repository's root
// would let a turn edit the rest of the repository, so it runs without edits.
// Its permission rules hold no absolute path, so a protected file inside the
// folder cannot be kept read only either.
func (opencode) Edit(folders, protect []string) ([]string, string) {
	for _, f := range folders {
		for _, p := range protect {
			if p == f || strings.HasPrefix(p, strings.TrimSuffix(f, "/")+"/") {
				return nil, "data_folder_inside"
			}
		}
		if gitAbove(f) {
			return nil, "opencode_repository_above"
		}
	}
	return folders, ""
}

// gitAbove says a folder above dir, and not dir itself, holds a .git: dir is
// inside a git repository whose root is higher up.
func gitAbove(dir string) bool {
	dir = filepath.Clean(dir)
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}

// OpenCode's system setting replaces its own agent prompt rather than
// appending a hint. Keep its native coding instructions and project
// AGENTS.md; AgentBus MCP provides the delegation instructions.
func (opencode) OwnInstructions([]string, string) string { return "opencode_no_instruction_flag" }

// OwnTools: the turn config owns its named AgentBus server; other servers
// are left to OpenCode's normal config merge.
func (opencode) OwnTools([]string, string) string { return "" }

// Native: OpenCode reads the first of AGENTS.md, CLAUDE.md and CONTEXT.md it
// finds from its folder up (session/instruction.ts); AGENTS.md comes first.
func (opencode) Native(_ *os.Root, name string) bool { return name == "AGENTS.md" }

// opencodeSessionShape is an OpenCode session id: "ses_", 12 hex digits of
// time and 14 base62 characters (id/id.ts).
var opencodeSessionShape = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)

// ResumeID is the sessionID of the lines --format json prints: every one
// carries it, with its type (cli/cmd/run.ts, emit).
func (opencode) ResumeID(line []byte, current string) string {
	if current != "" {
		return current
	}
	var v struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionID"`
	}
	if json.Unmarshal(line, &v) == nil && v.Type != "" && opencodeSessionShape.MatchString(v.SessionID) {
		return v.SessionID
	}
	return current
}

// Args: opencode run, its events as JSON lines, as the run's own agent
// (TurnEnv). The model is the run's config's (WireOpenRouter). The prompt
// comes after "--", so it is never read as a flag.
//
// --standalone: since opencode 2, run hands the turn to a background service
// shared by every opencode of the user, on one fixed port, started with
// whatever config its first caller had (cli/src/commands/commands.ts,
// services/standalone.ts, opencode 54b4698). The run's config and the
// service's path for its calls would not reach it: seen live with opencode
// 2.1.1 on 2026-11-24, a turn failed with "Agent not found: \"agentbus\"". A
// standalone run starts a private server of its own, which inherits the
// run's environment and folder, and ends with it.
func (opencode) Args(t Turn) []string {
	a := []string{"run", "--standalone", "--format", "json", "--agent", opencodeAgent}
	if t.ResumeID != "" {
		a = append(a, "--session", t.ResumeID)
	}
	return append(a, "--", t.Prompt)
}
