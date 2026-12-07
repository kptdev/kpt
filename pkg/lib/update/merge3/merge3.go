// Copyright 2025,2026 The kpt Authors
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

package merge3

import (
	ko "github.com/kptdev/kpt/api/kubeobject"
	pkgerrors "github.com/pkg/errors"
	"k8s.io/kube-openapi/pkg/validation/spec"
	"sigs.k8s.io/kustomize/kyaml/kio"
	"sigs.k8s.io/kustomize/kyaml/kio/filters"
	"sigs.k8s.io/kustomize/kyaml/openapi"
	kyaml "sigs.k8s.io/kustomize/kyaml/yaml"
	sigsyaml "sigs.k8s.io/yaml"
)

// Merge performs a 3-way merge of original, updated and destination resources.
func Merge(original, updated, destination ko.KubeObjects, additionalSchemas []byte, preserveNulls bool) (ko.KubeObjects, error) {
	schemas, err := parseAdditionalSchemas(additionalSchemas)
	if err != nil {
		return nil, pkgerrors.Wrap(err, "error adding schema")
	}

	o, u, d := original.CopyToResourceNodes(), updated.CopyToResourceNodes(), destination.CopyToResourceNodes()

	tl := tuples{matcher: &resourceMergeMatcher{}, preserveNulls: preserveNulls, schemas: schemas}
	for i := range o {
		if err := tl.addOriginal(o[i]); err != nil {
			return nil, err
		}
	}
	for i := range u {
		if err := tl.addUpdated(u[i]); err != nil {
			return nil, err
		}
	}
	for i := range d {
		if err := tl.addDest(d[i]); err != nil {
			return nil, err
		}
	}
	merged, err := MergeTuples(tl)
	if err != nil {
		return nil, err
	}
	return ko.MoveToKubeObjects(merged), nil
}

func MergeTuples(tl tuples) (kio.ResourceNodeSlice, error) {
	var output kio.ResourceNodeSlice
	for i := range tl.tuplelist {
		t := tl.tuplelist[i]
		strategy := GetHandlingStrategy(t.original, t.updated, t.dest)
		switch strategy {
		case filters.Merge:
			node, err := t.merge()
			if err != nil {
				return nil, err
			}
			if node != nil {
				output = append(output, node)
			}
		case filters.KeepDest:
			output = append(output, t.dest)
		case filters.KeepUpdated:
			output = append(output, t.updated)
		case filters.KeepOriginal:
			output = append(output, t.original)
		case filters.Skip:
			// do nothing
		}
	}
	return output, nil
}

// parseAdditionalSchemas parses an OpenAPI definitions payload into a per-GVK
// schema map so Merge can supply CRD schemas to walk.Walker without mutating
// kyaml's global OpenAPI registry.
func parseAdditionalSchemas(additionalSchemas []byte) (map[kyaml.TypeMeta]*openapi.ResourceSchema, error) {
	if len(additionalSchemas) == 0 {
		return nil, nil
	}
	var swagger spec.Swagger
	if err := sigsyaml.Unmarshal(additionalSchemas, &swagger); err != nil {
		return nil, err
	}
	schemas := make(map[kyaml.TypeMeta]*openapi.ResourceSchema, len(swagger.Definitions))
	for k := range swagger.Definitions {
		d := swagger.Definitions[k]
		gvk, found := d.Extensions[kubernetesGVKExtensionKey]
		if !found {
			continue
		}
		exts, ok := gvk.([]any)
		if !ok {
			continue
		}
		for _, ext := range exts {
			if tm, ok := gvkExtToTypeMeta(ext); ok {
				schemas[tm] = &openapi.ResourceSchema{Schema: &d}
			}
		}
	}
	return schemas, nil
}

func gvkExtToTypeMeta(ext any) (kyaml.TypeMeta, bool) {
	m, ok := ext.(map[string]any)
	if !ok {
		return kyaml.TypeMeta{}, false
	}
	kind, ok := m["kind"].(string)
	if !ok || kind == "" {
		return kyaml.TypeMeta{}, false
	}
	version, ok := m["version"].(string)
	if !ok || version == "" {
		return kyaml.TypeMeta{}, false
	}
	apiVersion := version
	if group, ok := m["group"].(string); ok && group != "" {
		apiVersion = group + "/" + version
	}
	return kyaml.TypeMeta{Kind: kind, APIVersion: apiVersion}, true
}
