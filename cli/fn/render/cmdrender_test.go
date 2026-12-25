// Copyright 2021,2026 The kpt Authors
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

package render

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kptdev/kpt/internal/testutil"
	"github.com/kptdev/kpt/pkg/printer/fake"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCmd_flagAndArgParsing_Symlink(t *testing.T) {
	dir := t.TempDir()
	defer testutil.Chdir(t, dir)()

	if runtime.GOOS == "windows" {
		t.Skip("skipping symlink render test on Windows")
	}

	err := os.MkdirAll(filepath.Join(dir, "path", "to", "pkg", "dir"), 0700)
	assert.NoError(t, err)
	err = os.Symlink(filepath.Join("path", "to", "pkg", "dir"), "foo")
	assert.NoError(t, err)

	// verify the branch ref is set to the correct value
	r := NewRunner(fake.CtxWithDefaultPrinter(), "kpt")
	r.Command.RunE = NoOpRunE
	r.Command.SetArgs([]string{"foo"})
	err = r.Command.Execute()
	assert.NoError(t, err)
	assert.Equal(t, strings.ToLower(filepath.Join("path", "to", "pkg", "dir")), strings.ToLower(r.pkgPath))
}

func TestCmd_timeoutFlag(t *testing.T) {
	testCases := map[string]struct {
		args        []string
		expected    time.Duration
		expectedErr string
	}{
		"not set uses the runtime default": {
			args:     []string{},
			expected: 0,
		},
		"valid duration": {
			args:     []string{"--timeout", "30s"},
			expected: 30 * time.Second,
		},
		"negative duration": {
			args:        []string{"--timeout", "-1s"},
			expectedErr: "invalid timeout -1s: must not be negative",
		},
		"not a duration": {
			args:        []string{"--timeout", "soon"},
			expectedErr: "invalid argument \"soon\" for \"--timeout\" flag",
		},
	}

	for tn, tc := range testCases {
		t.Run(tn, func(t *testing.T) {
			r := NewRunner(fake.CtxWithDefaultPrinter(), "kpt")
			r.Command.RunE = NoOpRunE
			r.Command.SilenceErrors = true
			r.Command.SilenceUsage = true
			r.Command.SetArgs(append([]string{t.TempDir()}, tc.args...))

			err := r.Command.Execute()
			if tc.expectedErr != "" {
				assert.ErrorContains(t, err, tc.expectedErr)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tc.expected, r.RunnerOptions.Timeout)
		})
	}
}

func TestRenderExclusions(t *testing.T) {
	pkg := t.TempDir()
	const kptfile = "apiVersion: kpt.dev/v1\nkind: Kptfile\nmetadata:\n  name: example\n"
	const resources = `apiVersion: v1
kind: ConfigMap
metadata:
  name: fn-config
  namespace: default
  labels:
    app: example
    role: config
  annotations:
    config.kubernetes.io/local-config: "true"
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: keep
  namespace: default
  labels:
    app: example
`
	require.NoError(t, os.WriteFile(filepath.Join(pkg, "Kptfile"), []byte(kptfile), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(pkg, "resources.yaml"), []byte(resources), 0600))

	t.Run("exclude Kptfile from output directory", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out")
		cmd := NewCommand(fake.CtxWithDefaultPrinter(), "kpt")
		cmd.SetArgs([]string{"--exclude-kind", "Kptfile", "--output", out, pkg})
		require.NoError(t, cmd.Execute())
		assert.NoFileExists(t, filepath.Join(out, "Kptfile"))
		assert.FileExists(t, filepath.Join(out, "resources.yaml"))
	})

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"wrapped output", []string{"-o", "stdout", "--exclude-annotations", "config.kubernetes.io/local-config=true"}},
		{"repeated labels", []string{"-o", "unwrap", "--exclude-labels", "app=example", "--exclude-labels", "role=config"}},
		{"combined flags", []string{"-o", "unwrap", "--exclude-api-version", "v1", "--exclude-namespace", "default", "--exclude-name", "fn-config"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := NewCommand(fake.CtxWithPrinter(&out, io.Discard), "kpt")
			cmd.SetArgs(append(tc.args, pkg))
			require.NoError(t, cmd.Execute())
			assert.NotContains(t, out.String(), "name: fn-config")
			assert.Contains(t, out.String(), "name: keep")
			assert.Contains(t, out.String(), "kind: Kptfile")
			assert.Equal(t, tc.args[1] == "stdout", strings.Contains(out.String(), "kind: ResourceList"))
		})
	}

	t.Run("reject in-place exclusion", func(t *testing.T) {
		cmd := NewCommand(fake.CtxWithDefaultPrinter(), "kpt")
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"--exclude-kind", "Kptfile", pkg})
		require.ErrorContains(t, cmd.Execute(), "--output")
	})

	got, err := os.ReadFile(filepath.Join(pkg, "Kptfile"))
	require.NoError(t, err)
	assert.Equal(t, kptfile, string(got))
}

// NoOpRunE is a noop function to replace the run function of a command.  Useful for testing argument parsing.
var NoOpRunE = func(_ *cobra.Command, _ []string) error { return nil }
