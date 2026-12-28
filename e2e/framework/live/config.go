// Copyright 2021-2026 The kpt Authors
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
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"sigs.k8s.io/kustomize/kyaml/yaml"
)

type TestCaseConfig struct {
	// ExitCode is the expected exit code from the kpt commands. Default: 0
	ExitCode int `yaml:"exitCode,omitempty"`

	// StdErr is the expected standard error output. Default: ""
	StdErr string `yaml:"stdErr,omitempty"`

	// StdOut is the expected standard output from running the command.
	// Default: ""
	StdOut string `yaml:"stdOut,omitempty"`

	// OptionalStdOut is a list of lines that are optional in the standard
	// output from running the command.
	// Default: nil
	OptionalStdOut []string `yaml:"optionalStdOut,omitempty"`

	// Inventory is the expected list of resource present in the inventory.
	Inventory []InventoryEntry `yaml:"inventory,omitempty"`

	// NoResourceGroup defines whether the RG CRD should be present in the cluster
	// when the test starts.
	NoResourceGroup bool `yaml:"noResourceGroup,omitempty"`

	// Parallel defines whether the test can be run in parallel with other
	// tests. The primary requirement here is that the test doesn't create,
	// update, or delete any cluster-scoped resources.
	Parallel bool `yaml:"parallel,omitempty"`

	// KptArgs is a list of args that will be provided to the kpt command
	// when running the test.
	KptArgs []string `yaml:"kptArgs,omitempty"`

	// Steps is a list of kpt or kubectl commands that are run one after the
	// other in the same copy of the package. It can not be used together
	// with KptArgs, ExitCode, StdOut, StdErr and Inventory.
	Steps []Step `yaml:"steps,omitempty"`
}

// Step is one command in a test case and what is expected from it. Exactly
// one of KptArgs and KubectlArgs must be set.
type Step struct {
	// KptArgs is a list of args that will be provided to the kpt command.
	KptArgs []string `yaml:"kptArgs,omitempty"`

	// KubectlArgs is a list of args that will be provided to the kubectl
	// command.
	KubectlArgs []string `yaml:"kubectlArgs,omitempty"`

	// ExitCode is the expected exit code of the command. Default: 0
	ExitCode int `yaml:"exitCode,omitempty"`

	// StdOut is the expected standard output. If it is not set, the
	// standard output is not checked. An empty string means that the
	// output must be empty.
	StdOut *string `yaml:"stdOut,omitempty"`

	// StdErr is the expected standard error output. If it is not set, the
	// standard error output is not checked. An empty string means that the
	// output must be empty.
	StdErr *string `yaml:"stdErr,omitempty"`

	// StdOutContains is a list of strings that must be in the standard
	// output.
	StdOutContains []string `yaml:"stdOutContains,omitempty"`

	// StdOutNotContains is a list of strings that must not be in the
	// standard output.
	StdOutNotContains []string `yaml:"stdOutNotContains,omitempty"`

	// StdErrContains is a list of strings that must be in the standard
	// error output.
	StdErrContains []string `yaml:"stdErrContains,omitempty"`

	// StdErrNotContains is a list of strings that must not be in the
	// standard error output.
	StdErrNotContains []string `yaml:"stdErrNotContains,omitempty"`

	// Files is a list of checks on files in the package after the command
	// has run.
	Files []FileCheck `yaml:"files,omitempty"`

	// Inventory is the expected list of resources in the inventory after
	// the command has run. If it is empty, the inventory is not checked.
	Inventory []InventoryEntry `yaml:"inventory,omitempty"`
}

// command returns the name and the args of the command that the step runs.
func (s Step) command() (string, []string) {
	if len(s.KubectlArgs) != 0 {
		return "kubectl", s.KubectlArgs
	}
	return "kpt", s.KptArgs
}

// FileCheck defines what a file in the package must and must not contain.
type FileCheck struct {
	// Path is the path of the file, relative to the package.
	Path string `yaml:"path,omitempty"`

	// Contains is a list of strings that must be in the file.
	Contains []string `yaml:"contains,omitempty"`

	// NotContains is a list of strings that must not be in the file.
	NotContains []string `yaml:"notContains,omitempty"`
}

// InventoryEntry defines an entry in an inventory list.
type InventoryEntry struct {
	Group     string `yaml:"group,omitempty"`
	Kind      string `yaml:"kind,omitempty"`
	Name      string `yaml:"name,omitempty"`
	Namespace string `yaml:"namespace,omitempty"`
}

func ReadTestCaseConfig(t *testing.T, path string) TestCaseConfig {
	configPath := filepath.Join(path, "config.yaml")
	b, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("unable to read test config at %s", configPath)
	}

	config, err := parseTestCaseConfig(b)
	if err != nil {
		t.Fatalf("unable to unmarshal test config file %s: %v", configPath, err)
	}
	return config
}

func parseTestCaseConfig(b []byte) (TestCaseConfig, error) {
	var config TestCaseConfig
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil && !errors.Is(err, io.EOF) {
		return config, err
	}
	if len(config.Steps) == 0 {
		return config, nil
	}
	var fields map[string]any
	if err := yaml.Unmarshal(b, &fields); err != nil {
		return config, err
	}
	for _, name := range []string{"kptArgs", "exitCode", "stdOut", "stdErr", "inventory"} {
		if _, found := fields[name]; found {
			return config, fmt.Errorf("%s must be set in the steps", name)
		}
	}
	for i, step := range config.Steps {
		if err := validateStep(step); err != nil {
			return config, fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return config, nil
}

func validateStep(step Step) error {
	if (len(step.KptArgs) == 0) == (len(step.KubectlArgs) == 0) {
		return errors.New("exactly one of kptArgs and kubectlArgs must be set")
	}
	for _, file := range step.Files {
		if !filepath.IsLocal(file.Path) {
			return fmt.Errorf("file path %q must be a relative path inside the package", file.Path)
		}
	}
	return nil
}
