package executor

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/executor/providercli"
)

func cliHomeBootstrapScript(adapter providercli.Adapter, provider string) string {
	persistDir := providercli.HomeRoot + "/" + provider
	link := sandboxWorkdir + "/" + adapter.HomeDirName()
	script := fmt.Sprintf(`set -e
mkdir -p "%[1]s"
if [ -L "%[2]s" ]; then
  if [ "$(readlink -f "%[2]s")" != "$(readlink -f "%[1]s")" ]; then ln -sfn "%[1]s" "%[2]s"; fi
elif [ -d "%[2]s" ]; then
  cp -an "%[2]s"/. "%[1]s"/ && rm -rf "%[2]s" && ln -s "%[1]s" "%[2]s"
elif [ -e "%[2]s" ]; then
  echo "%[2]s exists and is not a directory" >&2; exit 1
else
  ln -s "%[1]s" "%[2]s"
fi
`, persistDir, link)
	if provider == "claude-code" {
		// Older images don't set CLAUDE_CONFIG_DIR, so Claude Code reads
		// ~/.claude.json rather than <home dir>/.claude.json — the file the
		// MCP sync writes. Point the legacy path at the same file.
		script += fmt.Sprintf(`if [ -z "$CLAUDE_CONFIG_DIR" ]; then
  legacy="%[1]s/.claude.json"; new="%[2]s/.claude.json"
  if [ -f "$legacy" ] && [ ! -L "$legacy" ] && [ ! -e "$new" ]; then mv "$legacy" "$new"; fi
  if [ ! -e "$legacy" ] && [ ! -L "$legacy" ]; then ln -s "$new" "$legacy"; fi
fi
`, sandboxWorkdir, persistDir)
	}
	return script
}

// syncProviderCLIConfig bootstraps a provider_cli agent's CLI home
// directory's persistent-volume target (idempotent, safe to re-run on
// every attach — same contract environmentssh.go's
// BootstrapEnvironmentSSH already relies on for the SSH host key) and
// syncs its configured MCP servers (and, for adapters that support it,
// skills — see providercli.Adapter.SupportsSkillSync) into the CLI's own
// config files. This is the ONLY channel through which a provider_cli
// agent's Paca-configured MCP servers/skills ever reach the model: Goose
// ignores its own extension/skill config entirely once a CLI provider is
// active (see internal/executor/providercli's package doc comment).
func (e *Executor) syncProviderCLIConfig(ctx context.Context, backendRef string, cfg agent.Config, trigger agent.Trigger) error {
	adapter, ok := providercli.Get(cfg.CLIProvider)
	if !ok {
		return fmt.Errorf("unknown cli_provider %q", cfg.CLIProvider)
	}

	// 1. Ensure this provider's persisted home directory exists and that
	// ~/<HomeDirName> points at it. Current agent-server images bake the
	// symlink in (services/agent-server/Dockerfile), so a login made before
	// this ever runs (e.g. from the environment terminal, before the first
	// conversation) already lands on the persistent volume; only the
	// symlink's target, which lives on the runtime-mounted volume, has to be
	// created here. Environments created from an OLDER image have a real
	// ~/<HomeDirName> instead: it is migrated non-destructively (contents
	// copied without overwriting what is already on the volume, and the
	// directory removed only after the copy succeeded) so a login made
	// before this ran is never lost. Idempotent.
	if out, code, err := e.sandboxMgr.ExecEnvironment(ctx, backendRef, []string{"/bin/sh", "-c", cliHomeBootstrapScript(adapter, cfg.CLIProvider)}); err != nil || code != 0 {
		return fmt.Errorf("bootstrap cli home: exit %d: %s: %w", code, out, err)
	}

	// 2. Read the current content of every file the adapter wants to merge
	// into, so SyncFiles can preserve unrelated user/CLI-set keys instead
	// of blindly overwriting them. A non-zero exit (file doesn't exist
	// yet) simply leaves that path unset in existing — every adapter
	// treats a missing entry the same as "".
	existing := map[string]string{}
	for _, relPath := range adapter.MergeableFiles() {
		out, code, err := e.sandboxMgr.ExecEnvironment(ctx, backendRef, []string{"cat", sandboxWorkdir + "/" + relPath})
		if err != nil {
			return fmt.Errorf("read existing %s: %w", relPath, err)
		}
		if code == 0 {
			existing[relPath] = out
		}
	}

	// 3. Render + upload. mcpServers appends the built-in Paca MCP server
	// LAST (same ordering buildMCPServers uses for its ACP-shaped list),
	// so a same-named user-configured entry can never shadow it once every
	// adapter's map-keyed-by-name SyncFiles assigns over it. Without this,
	// a provider_cli agent would have no way to reach Paca's own platform
	// tools (task/comment context, read_conversation, repo tools) at all —
	// Goose's own ACP-level list is ignored entirely once a CLI provider
	// is active, so this sync is the only channel left. prepareFileSkills
	// is the exact same filter+frontmatter-ensure step Goose's own skill
	// sync uses (skills.go) — only run at all when the adapter actually
	// consumes it.
	mcpServers := cfg.MCPServers
	if pacaSrv, ok := e.buildPacaMCPServerForCLI(trigger, cfg); ok {
		mcpServers = append(append([]agent.MCPServer{}, cfg.MCPServers...), pacaSrv)
	}
	var skills []agent.Skill
	if adapter.SupportsSkillSync() {
		skills = prepareFileSkills(cfg.Skills)
	}
	files, err := adapter.SyncFiles(existing, mcpServers, skills)
	if err != nil {
		return fmt.Errorf("build cli config sync files: %w", err)
	}
	entries, persistedDirs := persistedCLIEntries(adapter, files)
	// The files are written at their real location on the persistent volume
	// and extracted from "/", never through ~/<HomeDirName> (an absolute
	// symlink onto that volume): newer Docker daemons resolve an absolute
	// symlink met while extracting against the extraction directory instead
	// of the container root, so extracting under /home/goose put the config in
	// /home/goose/home/paca/workspaces/... where the CLI never read it, and
	// an agent silently lost its MCP servers (the Paca one included). The
	// persisted directories already exist (cliHomeBootstrapScript made them),
	// so they are excluded from the tar's generated directory entries.
	tarBuf, err := buildFileTar(entries, persistedDirs)
	if err != nil {
		return fmt.Errorf("build cli config tar: %w", err)
	}
	if tarBuf != nil {
		if err := e.sandboxMgr.CopyToEnvironment(ctx, backendRef, "/", tarBuf); err != nil {
			return fmt.Errorf("write cli config to environment: %w", err)
		}
	}
	return nil
}

// persistedCLIEntries maps an adapter's $HOME-relative files (".claude/...")
// onto the tar-relative path of the directory ~/<HomeDirName> points at
// (HomeRoot/<Name()> without its leading slash), so they can be extracted from
// "/" without going through the symlink. It also returns the set of existing
// ancestors of that directory, to keep out of the tar's directory entries.
// Paths outside HomeDirName (none today) are left $HOME-relative.
func persistedCLIEntries(adapter providercli.Adapter, files []providercli.FileEntry) ([]fileEntry, map[string]bool) {
	home := adapter.HomeDirName()
	persisted := strings.TrimPrefix(path.Join(providercli.HomeRoot, adapter.Name()), "/")
	entries := make([]fileEntry, 0, len(files))
	for _, f := range files {
		rel := f.RelPath
		switch {
		case rel == home:
			rel = persisted
		case strings.HasPrefix(rel, home+"/"):
			rel = persisted + strings.TrimPrefix(rel, home)
		default:
			rel = strings.TrimPrefix(path.Join(sandboxWorkdir, rel), "/")
		}
		entries = append(entries, fileEntry{RelPath: rel, Content: f.Content})
	}
	exclude := map[string]bool{}
	for _, base := range []string{persisted, strings.TrimPrefix(sandboxWorkdir, "/")} {
		for dir := base; dir != "." && dir != "" && dir != "/"; dir = path.Dir(dir) {
			exclude[dir] = true
		}
	}
	return entries, exclude
}

// attachEnvironmentSession gives an environment-backed conversation goose's
// own conversation memory back across turns, instead of the blank-context
// session/new call every one of its turns used before this existed: if a
// prior turn already recorded an acp_session_id for conversationID (see
// convRepo.SetACPSessionID below), this resumes it via session/load — per
// the ACP spec (and verified directly against a real goose serve instance,
// not assumed — see acp.Client.LoadSession's own doc comment), the Agent
// replays the session's entire prior history into its own context before
// this returns, so goose actually remembers everything this conversation
// has ever said, not just the single message the current turn is sending.
//
// Falls back to a fresh session/new (persisting the new id for next time)
// whenever there's no stored session yet — this conversation's very first
// environment turn, or convRepo is nil (see Executor's own doc comment on
// that field) — or the stored one no longer resolves. That second case is
// expected to happen sometimes, not a bug of its own: docker.Manager.
// recreateGoneEnvironmentContainer's self-heal path shares the environment's
// persisted workspace volume with whatever container preceded it, but
// starts goose's own on-disk session store (outside that volume) empty, so
// a session recorded before a container recreation is gone for good. A
// stale (failed-to-load) session is treated the same as no session at
// all — logged, not fatal — since a fresh session is always a safe,
// working fallback; the only thing lost is history a container recreation
// had already made unrecoverable. A failure to even *look up* the stored
// id is different and NOT treated this way — see the error branch below —
// since silently minting a fresh session there would overwrite a real,
// still-resumable one.
