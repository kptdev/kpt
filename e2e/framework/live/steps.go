// Copyright 2026 The kpt Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package live

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/tools/clientcmd"
)

// Step runs one command in a live scenario. Output combines stdout and stderr
// because events and command diagnostics may be interleaved.
type Step struct {
	Command  []string `yaml:"command"`
	Stdin    string   `yaml:"stdin,omitempty"`
	As       string   `yaml:"as,omitempty"`
	ExitCode int      `yaml:"exitCode,omitempty"`
	Contains []string `yaml:"contains,omitempty"`
	Excludes []string `yaml:"excludes,omitempty"`
	Output   string   `yaml:"output,omitempty"`
}

func (r *Runner) runSteps(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Join(r.Path, "resources"))))
	for i, step := range r.Config.Steps {
		require.NotEmpty(t, step.Command)
		t.Logf("step %d: %s", i+1, strings.Join(step.Command, " "))
		output := step.run(t, dir)
		for _, want := range step.Contains {
			require.Contains(t, output, want)
		}
		for _, unwanted := range step.Excludes {
			require.NotContains(t, output, unwanted)
		}
		if step.Output != "" {
			want, got := scenarioOutput(step.Output), scenarioOutput(output)
			// Status reports resources as they are observed, in no fixed order.
			if len(step.Command) >= 3 && slices.Equal(step.Command[:3], []string{"kpt", "live", "status"}) {
				require.ElementsMatch(t, want, got)
			} else {
				require.Equal(t, want, got)
			}
		}
	}
}

func (s Step) run(t *testing.T, dir string) string {
	t.Helper()
	args := s.Command[1:]
	switch s.Command[0] {
	case "read":
		require.Len(t, args, 1)
		data, err := os.ReadFile(filepath.Join(dir, args[0]))
		require.NoError(t, err)
		return string(data)
	case "copy":
		require.Len(t, args, 2)
		data, err := os.ReadFile(filepath.Join(dir, args[0]))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, args[1]), data, 0600))
		return ""
	case "symlink":
		require.Len(t, args, 2)
		require.NoError(t, os.Symlink(args[0], filepath.Join(dir, args[1])))
		return ""
	case "kpt", "kubectl":
	default:
		t.Fatalf("unsupported scenario command %q", s.Command[0])
	}

	cmd := exec.CommandContext(t.Context(), s.Command[0], args...)
	cmd.Dir = dir
	if s.Stdin != "" {
		file, err := os.Open(filepath.Join(dir, s.Stdin))
		require.NoError(t, err)
		defer file.Close()
		cmd.Stdin = file
	}
	if s.As != "" {
		// Impersonate only for this invocation. Never change the active context.
		cfg, err := clientcmd.LoadFromFile(os.Getenv("KUBECONFIG"))
		require.NoError(t, err)
		user := cfg.Contexts[cfg.CurrentContext].AuthInfo
		cfg.AuthInfos[user].Impersonate = s.As
		path := filepath.Join(t.TempDir(), "config")
		require.NoError(t, clientcmd.WriteToFile(*cfg, path))
		cmd.Env = append(os.Environ(), "KUBECONFIG="+path)
	}
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatalf("starting command: %v", err)
	}
	require.Equal(t, s.ExitCode, cmd.ProcessState.ExitCode(), "%s", out)
	return string(out)
}

// Events for different objects in a phase can arrive in any order.
func scenarioOutput(output string) []string {
	var lines []string
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasSuffix(line, " reconcile pending") ||
			strings.Contains(line, " unknown field") || strings.Contains(line, " unrecognized format ") {
			continue
		}
		lines = append(lines, line)
	}
	start := 0
	for i, line := range lines {
		if strings.HasSuffix(line, " phase started") {
			start = i + 1
		}
		if strings.HasSuffix(line, " phase finished") {
			slices.Sort(lines[start:i])
		}
	}
	return lines
}
