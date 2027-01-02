// Copyright 2025-2026 The kpt Authors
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
	"fmt"

	"sigs.k8s.io/kustomize/kyaml/kio/filters"
	"sigs.k8s.io/kustomize/kyaml/kio/kioutil"
	"sigs.k8s.io/kustomize/kyaml/openapi"
	"sigs.k8s.io/kustomize/kyaml/yaml"
	"sigs.k8s.io/kustomize/kyaml/yaml/walk"
)

// tuple wraps an original, updated, and dest tuple for a given Resource
type tuple struct {
	original,
	updated,
	dest *yaml.RNode

	schema        *openapi.ResourceSchema
	preserveNulls bool
}

// merge performs a 3-way merge on the tuple
func (t *tuple) merge() (*yaml.RNode, error) {
	var visitor walk.Visitor = &Visitor{}
	if t.preserveNulls {
		visitor = &NullPreservingVisitor{}
		// Associative-list walk continues after VisitList, so dest-null lists are
		// only kept if origin/updated are absent at that path.
		dropOriginUpdatedAtDestNulls(t.dest, t.original, t.updated)
	}

	return walk.Walker{
		// modified Visitor
		Visitor: visitor,
		Schema:  t.schema,

		// same as in merge3.Merge()
		VisitKeysAsScalars: true,
		Sources:            []*yaml.RNode{t.dest, t.original, t.updated},

		// added
		InferAssociativeLists: false,
	}.Walk()
}

// dropOriginUpdatedAtDestNulls hides origin/updated at dest-null list fields so
// kyaml walks them as empty nodes (its associative-list walk would otherwise
// drop the null). Update-driven deletes (updated also null) are left alone.
func dropOriginUpdatedAtDestNulls(dest, origin, updated *yaml.RNode) {
	if dest.YNode() == nil || dest.YNode().Kind != yaml.MappingNode {
		return
	}
	keys, _ := dest.Fields()
	for _, key := range keys {
		d, _ := dest.Pipe(yaml.Get(key))
		o, _ := origin.Pipe(yaml.Get(key))
		u, _ := updated.Pipe(yaml.Get(key))
		if d.IsTaggedNull() {
			if !u.IsTaggedNull() && !o.IsTaggedNull() && (isSeq(o) || isSeq(u)) {
				_ = origin.PipeE(yaml.Clear(key))
				_ = updated.PipeE(yaml.Clear(key))
			}
			continue
		}
		if d.YNode() != nil && d.YNode().Kind == yaml.MappingNode {
			dropOriginUpdatedAtDestNulls(d, o, u)
		}
	}
}

func isSeq(n *yaml.RNode) bool {
	return n.YNode() != nil && n.YNode().Kind == yaml.SequenceNode
}

type tuplelist []*tuple

// tuples combines nodes with the same GVK + N + NS
type tuples struct {
	tuplelist

	matcher filters.ResourceMatcher
	schemas map[yaml.TypeMeta]*openapi.ResourceSchema

	preserveNulls bool
}

func (ts *tuples) schemaFor(node *yaml.RNode) *openapi.ResourceSchema {
	if len(ts.schemas) == 0 || node == nil {
		return nil
	}
	meta, err := node.GetMeta()
	if err != nil || meta.Kind == "" || meta.APIVersion == "" {
		return nil
	}
	return ts.schemas[yaml.TypeMeta{Kind: meta.Kind, APIVersion: meta.APIVersion}]
}

// addOriginal adds an original node to the list, returning an error if such a Resource had already been added
func (ts *tuples) addOriginal(node *yaml.RNode) error {
	for i := range ts.tuplelist {
		t := ts.tuplelist[i]
		if ts.matcher.IsSameResource(addedNode(t), node) {
			if t.original != nil {
				return duplicateError("original", node.GetAnnotations()[kioutil.PathAnnotation])
			}
			t.original = node
			return nil
		}
	}
	ts.tuplelist = append(ts.tuplelist, &tuple{original: node, schema: ts.schemaFor(node), preserveNulls: ts.preserveNulls})
	return nil
}

// addUpdated adds an updated node to the list, combining it with an existing matching Resource if found
func (ts *tuples) addUpdated(node *yaml.RNode) error {
	for i := range ts.tuplelist {
		t := ts.tuplelist[i]
		if ts.matcher.IsSameResource(addedNode(t), node) {
			if t.updated != nil {
				return duplicateError("updated", node.GetAnnotations()[kioutil.PathAnnotation])
			}
			t.updated = node
			return nil
		}
	}
	ts.tuplelist = append(ts.tuplelist, &tuple{updated: node, schema: ts.schemaFor(node), preserveNulls: ts.preserveNulls})
	return nil
}

// addDest adds a dest node to the list, combining it with an existing matching Resource if found
func (ts *tuples) addDest(node *yaml.RNode) error {
	for i := range ts.tuplelist {
		t := ts.tuplelist[i]
		if ts.matcher.IsSameResource(addedNode(t), node) {
			if t.dest != nil {
				return duplicateError("dest", node.GetAnnotations()[kioutil.PathAnnotation])
			}
			t.dest = node
			return nil
		}
	}
	ts.tuplelist = append(ts.tuplelist, &tuple{dest: node, schema: ts.schemaFor(node), preserveNulls: ts.preserveNulls})
	return nil
}

// addedNode returns one on the existing added nodes in the tuple
func addedNode(t *tuple) *yaml.RNode {
	if t.original != nil {
		return t.original
	}
	if t.updated != nil {
		return t.updated
	}
	return t.dest
}

// duplicateError returns duplicate resources error
func duplicateError(source, filePath string) error {
	return fmt.Errorf(`found duplicate %q resources in file %q, please refer to "update" documentation for the fix`, source, filePath)
}
