package investigate_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/entireio/cli/cmd/entire/cli/agent/types"

	"github.com/entireio/entire-investigate/internal/bridge"
	"github.com/entireio/entire-investigate/internal/config"
	"github.com/entireio/entire-investigate/internal/investigate"
)

// standInDevin puts a `devin` on PATH that records how it was started and then
// takes its turn as a real agent would: it edits the findings and approves.
// It returns the folder with the recorded `args` and `prompt`.
func standInDevin(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in devin is a shell script")
	}
	bin, record := t.TempDir(), t.TempDir()
	script := `#!/bin/sh
for a in "$@"; do printf '[%s]' "$a"; done > "` + record + `/args"
cat > "` + record + `/prompt"
echo "devin was here" >> "$ENTIRE_INVESTIGATE_FINDINGS_DOC"
state=$(sed '1s/{/{"pending_turn":{"stance":"approve"},/' "$ENTIRE_INVESTIGATE_STATE_DOC")
printf '%s' "$state" > "$ENTIRE_INVESTIGATE_STATE_DOC"
`
	require.NoError(t, os.WriteFile(filepath.Join(bin, "devin"), []byte(script), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return record
}

func runWithDevin(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	deps := investigate.Deps{
		GetAgentsWithHooksInstalled: func(context.Context) []types.AgentName {
			return []types.AgentName{"claude-code", "devin"}
		},
		NewSilentError: silentPassthrough,
		SpawnerFor:     bridge.SpawnerFor,
	}
	var out, errOut bytes.Buffer
	cmd := investigate.NewCommand(deps)
	cmd.SetArgs(append([]string{"--agents", "devin", "--max-turns", "1", seedArg(t, "why is it slow")}, args...))
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err = cmd.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func TestDevin_TakesATurnWithoutSkippingApprovals(t *testing.T) {
	repo := setupInvestigateRepo(t)
	saveConfigForDevin(t)
	record := standInDevin(t)

	stdout, stderr, err := runWithDevin(t)

	require.NoError(t, err, stderr)
	require.Equal(t, "[-p]", readFile(t, record, "args"), "approvals and the trust check stay on unless asked")
	require.Contains(t, readFile(t, record, "prompt"), "You are agent: devin")
	require.Contains(t, stdout, "Stance: approve")
	require.Contains(t, stderr, "--devin-permission-mode dangerous")
	repo, err = filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	require.Contains(t, stderr, `"Write(`+repo+`/.git/entire-investigations/**)"`, "the rule has to cover where the run writes")
	require.Contains(t, stderr, "Devin only runs in a folder it trusts")
}

func TestDevin_PermissionModeReachesDevin(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	record := standInDevin(t)

	_, stderr, err := runWithDevin(t, "--devin-permission-mode", "dangerous")

	require.NoError(t, err, stderr)
	require.Equal(t, "[--permission-mode][dangerous][-p]", readFile(t, record, "args"))
	require.NotContains(t, stderr, "can't write findings")
}

func TestDevin_RejectsUnknownPermissionMode(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	record := standInDevin(t)

	_, _, err := runWithDevin(t, "--devin-permission-mode", "autonomous")

	require.ErrorContains(t, err, "must be one of normal, accept-edits, smart, dangerous")
	require.NoFileExists(t, filepath.Join(record, "args"), "devin must not start")
}

func TestDevin_OtherAgentsRunsSayNothingAboutDevin(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	deps := newTestDeps(t, []types.AgentName{"claude-code"}, []string{"claude-code"})
	_, deps.LoopRun = captureLoopRun()
	var errOut bytes.Buffer
	cmd := investigate.NewCommand(deps)
	cmd.SetArgs([]string{"--agents", "claude-code", seedArg(t, "topic")})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&errOut)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.NotContains(t, errOut.String(), "Devin")
}

func saveConfigForDevin(t *testing.T) {
	t.Helper()
	require.NoError(t, config.Save(context.Background(), &config.Config{Agents: []string{"claude-code", "devin"}}))
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(data)
}
