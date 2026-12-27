// Package devin starts the Devin CLI for an investigation turn. Devin reaches
// the Entire CLI as an external agent (entire-agent-devin), and the external
// agent protocol has no way to describe how an agent is spawned, so its argv
// lives here instead of beside the built-in agents' in the CLI module.
package devin

import (
	"context"
	"os/exec"
	"strings"

	"github.com/entireio/cli/cmd/entire/cli/agent/spawn"
)

// AgentName is the registry name entire-agent-devin reports.
const AgentName = "devin"

// PermissionModes are the values --permission-mode takes outside Devin's
// sandbox. "autonomous" is left out because Devin refuses it without --sandbox.
var PermissionModes = []string{"normal", "accept-edits", "smart", "dangerous"}

// spawner produces argv: devin [--permission-mode <mode>] -p; prompt via stdin.
//
// `-p` reads the prompt from stdin when it has no value, so it goes last. In
// that mode Devin cannot ask whether to trust the folder and exits with an error
// in one that is not trusted yet. --respect-workspace-trust false would skip
// that check; it is not passed, because trust is what keeps a cloned
// repository's own Devin hooks and MCP servers from running.
type spawner struct{ permissionMode string }

// NewSpawner returns a Spawner for Devin's non-interactive mode. An empty
// permissionMode leaves the mode to Devin's own configuration.
func NewSpawner(permissionMode string) spawn.Spawner { return spawner{permissionMode} }

func (spawner) Name() string { return AgentName }

func (s spawner) BuildCmd(ctx context.Context, env []string, prompt string) *exec.Cmd {
	var args []string
	if s.permissionMode != "" {
		args = append(args, "--permission-mode", s.permissionMode)
	}
	args = append(args, "-p")
	cmd := exec.CommandContext(ctx, "devin", args...)
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Env = env
	return cmd
}
