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

package update

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadResourcesFromDirectoryPackageBoundary(t *testing.T) {
	const kptfile = `apiVersion: kpt.dev/v1
kind: Kptfile
metadata:
  name: example
`
	const resource = `apiVersion: v1
kind: ConfigMap
metadata: # kpt-merge: default/example
  name: example
  namespace: default
`
	root := t.TempDir()
	child := filepath.Join(root, "child")
	require.NoError(t, os.Mkdir(child, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "Kptfile"), []byte(kptfile), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "config.yaml"), []byte(resource), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(child, "config.yaml"), []byte(resource), 0644))

	resourcePaths := func(directory string) []string {
		t.Helper()
		objects, err := loadResourcesFromDirectory(directory, "original")
		require.NoError(t, err)
		paths := make([]string, 0, len(objects))
		for _, object := range objects {
			paths = append(paths, filepath.ToSlash(object.PathAnnotation()))
		}
		return paths
	}

	require.ElementsMatch(t, []string{"config.yaml", "child/config.yaml"}, resourcePaths(root))

	require.NoError(t, os.WriteFile(filepath.Join(child, "Kptfile"), []byte(kptfile), 0644))
	require.Equal(t, []string{"config.yaml"}, resourcePaths(root))
	require.Equal(t, []string{"config.yaml"}, resourcePaths(child))
}
