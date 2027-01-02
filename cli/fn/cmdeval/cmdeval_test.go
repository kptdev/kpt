// Copyright 2019 The Kubernetes Authors.
// Copyright 2026,2027 The kpt Authors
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

package cmdeval

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kptdev/kpt/api/runneroptions"
	"github.com/kptdev/kpt/internal/testutil"
	"github.com/kptdev/kpt/pkg/printer/fake"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"sigs.k8s.io/kustomize/kyaml/fn/runtime/runtimeutil"
)

// TestRunFnCommand_preRunE verifies that preRunE correctly parses the commandline
// flags and arguments into the RunFns structure to be executed.
func TestRunFnCommand_preRunE(t *testing.T) {
	t.Setenv(runneroptions.PrefixEnvVar, "")
	tempDir, err := os.MkdirTemp("", "")
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	defer func() {
		_ = os.RemoveAll(tempDir)
	}()
	defer testutil.Chdir(t, filepath.Dir(tempDir))()
	dir := filepath.Base(tempDir)

	tests := []struct {
		name             string
		args             []string
		expectedFnConfig string
		expectedFn       *runtimeutil.FunctionSpec
		expectedStruct   *RunFns
		expectedExecArgs []string
		err              string
		path             string
		input            io.Reader
		output           io.Writer
		fnConfigPath     string
		network          bool
		mount            []string
		timeout          time.Duration
	}{
		{
			name: "config map",
			args: []string{"eval", dir, "--image", "foo:bar", "--", "a=b", "c=d", "e=f"},
			path: dir,
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {a: b, c: d, e: f}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name:   "config map stdin / stdout",
			args:   []string{"eval", "-", "--image", "foo:bar", "--", "a=b", "c=d", "e=f"},
			input:  os.Stdin,
			output: &bytes.Buffer{},
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {a: b, c: d, e: f}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name:   "config map dry-run",
			args:   []string{"eval", dir, "--image", "foo:bar", "-o", "stdout", "--", "a=b", "c=d", "e=f"},
			output: &bytes.Buffer{},
			path:   dir,
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {a: b, c: d, e: f}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name: "config map no args",
			args: []string{"eval", dir, "--image", "foo:bar"},
			path: dir,
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name:    "network enabled",
			args:    []string{"eval", dir, "--image", "foo:bar", "--network"},
			path:    dir,
			network: true,
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name:    "with network name",
			args:    []string{"eval", dir, "--image", "foo:bar", "--network"},
			path:    dir,
			network: true,
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name: "custom kind",
			args: []string{"eval", dir, "--image", "foo:bar", "--", "Foo", "g=h"},
			path: dir,
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {g: h}
kind: Foo
apiVersion: v1
`,
		},
		{
			name: "custom kind '=' in data",
			args: []string{"eval", dir, "--image", "foo:bar", "--", "Foo", "g=h", "i=j=k"},
			path: dir,
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {g: h, i: j=k}
kind: Foo
apiVersion: v1
`,
		},
		{
			name: "custom kind with storage mounts",
			args: []string{
				"eval", dir, "--mount", "type=bind,src=/mount/path,dst=/local/",
				"--mount", "type=volume,src=myvol,dst=/local/",
				"--mount", "type=tmpfs,dst=/local/",
				"--image", "foo:bar", "--", "Foo", "g=h", "i=j=k"},
			path:  dir,
			mount: []string{"type=bind,src=/mount/path,dst=/local/", "type=volume,src=myvol,dst=/local/", "type=tmpfs,dst=/local/"},
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {g: h, i: j=k}
kind: Foo
apiVersion: v1
`,
		},
		{
			name: "results_dir",
			args: []string{"eval", dir, "--results-dir", "foo/", "--image", "foo:bar", "--", "a=b", "c=d", "e=f"},
			path: dir,
			expectedStruct: &RunFns{
				Path:       dir,
				ResultsDir: "foo/",
				RunnerOptions: runneroptions.RunnerOptions{
					ImagePullPolicy: runneroptions.IfNotPresentPull,
					ImagePrefix:     runneroptions.GHCRImagePrefix,
					LogOptions:      runneroptions.DefaultLogOptions(),
				},
				Env:                   []string{},
				ContinueOnEmptyResult: true,
				Ctx:                   context.TODO(),
			},
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {a: b, c: d, e: f}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name: "config map multi args",
			args: []string{"eval", dir, "dir2", "--image", "foo:bar", "--", "a=b", "c=d", "e=f"},
			err:  "0 or 1 arguments supported",
		},
		{
			name: "config map not image",
			args: []string{"eval", dir, "--", "a=b", "c=d", "e=f"},
			err:  "must specify --image",
		},
		{
			name: "config map bad data",
			args: []string{"eval", dir, "--image", "foo:bar", "--", "a=b", "c", "e=f"},
			err:  "must have keys and values separated by",
		},
		{
			name: "match-labels without a value",
			args: []string{"eval", dir, "--image", "foo:bar", "--match-labels", "app"},
			err:  `--match-labels must have keys and values separated by =, got "app"`,
		},
		{
			name: "exclude-annotations without a value",
			args: []string{"eval", dir, "--image", "foo:bar", "--exclude-annotations", "foo"},
			err:  `--exclude-annotations must have keys and values separated by =, got "foo"`,
		},
		{
			name:    "timeout",
			args:    []string{"eval", dir, "--image", "foo:bar", "--timeout", "30s"},
			path:    dir,
			timeout: 30 * time.Second,
		},
		{
			name: "negative timeout",
			args: []string{"eval", dir, "--image", "foo:bar", "--timeout", "-1s"},
			err:  "invalid timeout -1s: must not be negative",
		},
		{
			name: "envs",
			args: []string{"eval", dir, "--env", "FOO=BAR", "-e", "BAR", "--image", "foo:bar"},
			path: dir,
			expectedStruct: &RunFns{
				Path: dir,
				RunnerOptions: runneroptions.RunnerOptions{
					ImagePullPolicy: runneroptions.IfNotPresentPull,
					ImagePrefix:     runneroptions.GHCRImagePrefix,
					LogOptions:      runneroptions.DefaultLogOptions(),
				},
				Env:                   []string{"FOO=BAR", "BAR"},
				ContinueOnEmptyResult: true,
				Ctx:                   context.TODO(),
			},
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name: "as current user",
			args: []string{"eval", dir, "--as-current-user", "--image", "foo:bar"},
			path: dir,
			expectedStruct: &RunFns{
				Path:          dir,
				AsCurrentUser: true,
				RunnerOptions: runneroptions.RunnerOptions{
					ImagePullPolicy: runneroptions.IfNotPresentPull,
					ImagePrefix:     runneroptions.GHCRImagePrefix,
					LogOptions:      runneroptions.DefaultLogOptions(),
				},
				Env:                   []string{},
				ContinueOnEmptyResult: true,
				Ctx:                   context.TODO(),
			},
			expectedFn: &runtimeutil.FunctionSpec{
				Container: runtimeutil.ContainerSpec{
					Image: "ghcr.io/kptdev/krm-functions-catalog/foo:bar",
				},
			},
			expectedFnConfig: `
metadata:
  name: function-input
data: {}
kind: ConfigMap
apiVersion: v1
`,
		},
		{
			name: "--fn-config flag",
			args: []string{"eval", dir, "--fn-config", "a/b/c", "--image", "foo:bar"},
			err:  "missing function config file: a/b/c",
		},
		{
			name: "--fn-config with function arguments",
			args: []string{"eval", dir, "--fn-config", "a/b/c", "--image", "foo:bar", "--", "a=b", "c=d", "e=f"},
			err:  "function arguments can only be specified without function config file",
		},
		{
			name: "exec args",
			args: []string{"eval", dir, "--exec", "execPath arg1 'arg2 arg3'", "--", "a=b", "c=d", "e=f"},
			path: dir,
			expectedFn: &runtimeutil.FunctionSpec{
				Exec: runtimeutil.ExecSpec{
					Path: "execPath",
				},
			},
			expectedExecArgs: []string{"arg1", "arg2 arg3"},
			expectedFnConfig: `
metadata:
  name: function-input
data: {a: b, c: d, e: f}
kind: ConfigMap
apiVersion: v1
`,
		},
	}

	for i := range tests {
		tt := tests[i]
		t.Run(tt.name, func(t *testing.T) {
			r := GetEvalFnRunner(context.TODO(), "kpt")
			// Don't run the actual command
			r.Command.Run = nil
			r.Command.RunE = func(cmd *cobra.Command, args []string) error { return nil }
			r.Command.SilenceErrors = true
			r.Command.SilenceUsage = true

			// hack due to https://github.com/spf13/cobra/issues/42
			root := &cobra.Command{Use: "root"}
			root.AddCommand(r.Command)
			root.SetArgs(tt.args)

			// error case
			err := r.Command.Execute()
			if tt.err != "" {
				if !assert.Error(t, err) {
					t.FailNow()
				}
				if !assert.Contains(t, err.Error(), tt.err) {
					t.FailNow()
				}
				// don't check anything else in error case
				return
			}

			// non-error case
			if !assert.NoError(t, err) {
				t.FailNow()
			}

			// check if Input was set
			if !assert.Equal(t, tt.input, r.runFns.Input) {
				t.FailNow()
			}

			// check if Output was set
			if !assert.Equal(t, tt.output, r.runFns.Output) {
				t.FailNow()
			}

			// check if Path was set
			if !assert.Equal(t, tt.path, r.runFns.Path) {
				t.FailNow()
			}

			// check if Network was set
			if tt.network {
				if !assert.Equal(t, tt.network, r.runFns.Network) {
					t.FailNow()
				}
			} else {
				if !assert.Equal(t, false, r.runFns.Network) {
					t.FailNow()
				}
			}

			if !assert.Equal(t, tt.fnConfigPath, r.runFns.FnConfigPath) {
				t.FailNow()
			}

			// check if the timeout was passed to the function runner
			if !assert.Equal(t, tt.timeout, r.runFns.RunnerOptions.Timeout) {
				t.FailNow()
			}

			if !assert.Equal(t, toStorageMounts(tt.mount), r.runFns.StorageMounts) {
				t.FailNow()
			}

			// check if function config was set
			if tt.expectedFnConfig != "" {
				actual := strings.TrimSpace(r.runFns.FnConfig.MustString())
				if !assert.Equal(t, strings.TrimSpace(tt.expectedFnConfig), actual) {
					t.FailNow()
				}
			}

			// check if function was set
			if tt.expectedFn != nil {
				if !assert.NotNil(t, r.runFns.Function) {
					t.FailNow()
				}
				if !assert.EqualValues(t, tt.expectedFn, r.runFns.Function) {
					t.FailNow()
				}
			}

			// check if exec arguments were set
			if len(tt.expectedExecArgs) != 0 {
				if !assert.EqualValues(t, tt.expectedExecArgs, r.runFns.ExecArgs) {
					t.FailNow()
				}
			}

			if tt.expectedStruct != nil {
				r.runFns.Function = nil
				r.runFns.FnConfig = nil
				// Zero out CEL fields for struct comparison since
				// CELEnvironment is a pointer and can't be compared
				// deterministically. CEL functionality is tested separately.
				r.runFns.RunnerOptions.CELEnvironment = nil
				r.runFns.RunnerOptions.CelCheckFrequency = 0
				r.runFns.RunnerOptions.CelCostLimit = 0
				tt.expectedStruct.FnConfigPath = tt.fnConfigPath
				if !assert.Equal(t, *tt.expectedStruct, r.runFns) {
					t.FailNow()
				}
			}
		})
	}
}

func TestParseSelectorMap(t *testing.T) {
	tests := []struct {
		name      string
		selectors []string
		expected  map[string]string
		err       string
	}{
		{
			name: "no selectors",
		},
		{
			name:      "key and value",
			selectors: []string{"app=nginx", "tier=web"},
			expected:  map[string]string{"app": "nginx", "tier": "web"},
		},
		{
			name:      "value containing =",
			selectors: []string{"config.kubernetes.io/x=a=b"},
			expected:  map[string]string{"config.kubernetes.io/x": "a=b"},
		},
		{
			name:      "empty value",
			selectors: []string{"app="},
			expected:  map[string]string{"app": ""},
		},
		{
			name:      "missing =",
			selectors: []string{"app=nginx", "tier"},
			err:       `--match-labels must have keys and values separated by =, got "tier"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual, err := parseSelectorMap("match-labels", tt.selectors)
			if tt.err != "" {
				assert.EqualError(t, err, tt.err)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.expected, actual)
		})
	}
}

func TestCmd_flagAndArgParsing_Symlink(t *testing.T) {
	dir, err := os.MkdirTemp("", "")
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	defer os.RemoveAll(dir)
	defer testutil.Chdir(t, dir)()

	if runtime.GOOS == "windows" {
		t.Skip("skipping test due to symlink creation failure (requires admin/developer mode on Windows)")
	}

	err = os.MkdirAll(filepath.Join(dir, "path", "to", "pkg", "dir"), 0700)
	assert.NoError(t, err)
	err = os.Symlink(filepath.Join("path", "to", "pkg", "dir"), "foo")
	assert.NoError(t, err)

	// verify the branch ref is set to the correct value
	r := GetEvalFnRunner(fake.CtxWithDefaultPrinter(), "kpt")
	r.Command.RunE = NoOpRunE
	r.Command.SetArgs([]string{"foo", "-i", "bar:v0.1"})
	err = r.Command.Execute()
	assert.NoError(t, err)
	assert.Equal(t, strings.ToLower(filepath.Join("path", "to", "pkg", "dir")), strings.ToLower(r.runFns.Path))
}

// NoOpRunE is a noop function to replace the run function of a command.  Useful for testing argument parsing.
var NoOpRunE = func(cmd *cobra.Command, args []string) error { return nil }
