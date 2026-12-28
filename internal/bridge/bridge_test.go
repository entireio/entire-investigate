package bridge_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/entireio/cli/cmd/entire/cli/agent/types"

	"github.com/entireio/entire-investigate/internal/bridge"
)

// An agent that is a program of its own, as Devin's is, is found on PATH.
func TestAgentsWithHooksInstalled_FindsAnExternalAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in agent is a shell script")
	}
	repo, bin := t.TempDir(), t.TempDir()
	require.NoError(t, exec.CommandContext(t.Context(), "git", "init", "-q", repo).Run())
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".entire"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".entire", "settings.local.json"), []byte(`{"external_agents":true}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "entire-agent-standin"), []byte(`#!/bin/sh
case "$1" in
info) echo '{"protocol_version":1,"name":"standin","type":"Stand-in","description":"x","hook_names":["stop"],"capabilities":{"hooks":true}}' ;;
are-hooks-installed) echo '{"installed":true}' ;;
*) echo '{}' ;;
esac
`), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(repo)

	require.Contains(t, bridge.AgentsWithHooksInstalled(t.Context()), types.AgentName("standin"))
}
