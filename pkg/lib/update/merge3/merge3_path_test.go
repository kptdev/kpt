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

package merge3_test

import (
	"strings"
	"testing"

	ko "github.com/kptdev/kpt/api/kubeobject"
	"github.com/kptdev/kpt/pkg/lib/update/merge3"
	"github.com/stretchr/testify/require"
)

func TestMergeResourcePath(t *testing.T) {
	const resource = `apiVersion: v1
kind: ConfigMap
metadata: # kpt-merge: default/example
  name: example
  namespace: default
data:
  version: original
`
	const originalPath = "config.yaml"
	const movedPath = "nested/config.yaml"
	upstream := strings.Replace(resource, "version: original", "version: updated", 1)
	local := resource + "  local: kept\n"

	for _, tt := range []struct {
		name         string
		upstreamPath string
		want         map[string]map[string]string
	}{
		{
			name:         "same path",
			upstreamPath: originalPath,
			want: map[string]map[string]string{
				originalPath: {"version": "updated", "local": "kept"},
			},
		},
		{
			name:         "moved upstream",
			upstreamPath: movedPath,
			want: map[string]map[string]string{
				originalPath: {"version": "original", "local": "kept"},
				movedPath:    {"version": "updated"},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original, err := ko.ReadKubeObjectsFromFile(originalPath, resource)
			require.NoError(t, err)
			updated, err := ko.ReadKubeObjectsFromFile(tt.upstreamPath, upstream)
			require.NoError(t, err)
			destination, err := ko.ReadKubeObjectsFromFile(originalPath, local)
			require.NoError(t, err)

			merged, err := merge3.Merge(original, updated, destination, nil, false)
			require.NoError(t, err)
			require.Len(t, merged, len(tt.want))
			got := make(map[string]map[string]string, len(merged))
			for _, object := range merged {
				data, found, err := object.NestedStringMap("data")
				require.NoError(t, err)
				require.True(t, found)
				got[object.PathAnnotation()] = data
			}
			require.Equal(t, tt.want, got)
		})
	}
}
