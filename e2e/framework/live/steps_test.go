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
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunSteps(t *testing.T) {
	dir := t.TempDir()
	resources := filepath.Join(dir, "resources")
	require.NoError(t, os.Mkdir(resources, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(resources, "source"), []byte("initial"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(`steps:
  - command: [copy, source, target]
  - command: [read, target]
    contains: [initial]
    excludes: [unexpected]
    output: initial
`), 0600))
	config := ReadTestCaseConfig(t, dir)
	require.Len(t, config.Steps, 2)
	(&Runner{Config: config, Path: dir}).Run(t)
	require.NoFileExists(t, filepath.Join(resources, "target"))
}

func TestScenarioOutput(t *testing.T) {
	output := `apply phase started
pod/b apply successful
pod/a apply successful
apply phase finished
reconcile phase started
pod/a reconcile pending
pod/b reconcile successful
pod/a reconcile successful
reconcile phase finished`
	require.Equal(t, []string{
		"apply phase started", "pod/a apply successful", "pod/b apply successful", "apply phase finished",
		"reconcile phase started", "pod/a reconcile successful", "pod/b reconcile successful", "reconcile phase finished",
	}, scenarioOutput(output))
}
