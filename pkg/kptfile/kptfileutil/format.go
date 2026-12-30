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

package kptfileutil

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	kptfilev1 "github.com/kptdev/kpt/api/kptfile/v1"
	"sigs.k8s.io/kustomize/kyaml/yaml"
)

// marshalWithFormatOf marshals a Kptfile to YAML bytes, keeping the comments
// and quotes of the existing Kptfile content.
func marshalWithFormatOf(existing []byte, k any) ([]byte, error) {
	b, err := marshalKptfile(k)
	if err != nil {
		return nil, err
	}
	var from, to yaml.Node
	if err := yaml.Unmarshal(existing, &from); err != nil || from.IsZero() {
		// There is no format to keep, the content is replaced.
		return b, nil
	}
	if err := yaml.Unmarshal(b, &to); err != nil {
		return nil, err
	}
	copyFormat(from.Content[0], to.Content[0])
	copyComments(&from, &to)
	return marshalKptfile(&to)
}

// copyFormat copies comments and quotes between the nodes that from and to have
// in common. It does not change any value in to.
func copyFormat(from, to *yaml.Node) {
	copyComments(from, to)
	if from.Kind != to.Kind {
		return
	}
	switch to.Kind {
	case yaml.ScalarNode:
		quotes := from.Style & (yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle)
		isBlock := to.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
		if quotes != 0 && to.ShortTag() == yaml.NodeTagString && (!isBlock || from.Value == to.Value) {
			to.Style = quotes
		}
	case yaml.MappingNode:
		to.Style = from.Style & yaml.FlowStyle
		copyFieldFormat(from, to)
	case yaml.SequenceNode:
		to.Style = from.Style & yaml.FlowStyle
		copyItemFormat(from, to)
	}
}

// copyComments keeps the comments that to already has.
func copyComments(from, to *yaml.Node) {
	to.HeadComment = cmp.Or(to.HeadComment, from.HeadComment)
	to.LineComment = cmp.Or(to.LineComment, from.LineComment)
	to.FootComment = cmp.Or(to.FootComment, from.FootComment)
}

func copyFieldFormat(from, to *yaml.Node) {
	for i := 0; i < len(from.Content); i += 2 {
		for j := 0; j < len(to.Content); j += 2 {
			if from.Content[i].Value == to.Content[j].Value {
				copyFormat(from.Content[i], to.Content[j])
				copyFormat(from.Content[i+1], to.Content[j+1])
			}
		}
	}
}

// copyItemFormat pairs list items by content first and then by function. The
// index is not used because a merge can move items.
func copyItemFormat(from, to *yaml.Node) {
	oldItems, newItems := slices.Clone(from.Content), slices.Clone(to.Content)
	for _, key := range []func(*yaml.Node) string{contentKey, functionKey} {
		newItems = slices.DeleteFunc(newItems, func(item *yaml.Node) bool {
			itemKey := key(item)
			i := slices.IndexFunc(oldItems, func(old *yaml.Node) bool {
				return itemKey != "" && key(old) == itemKey
			})
			if i < 0 {
				return false
			}
			copyFormat(oldItems[i], item)
			oldItems = slices.Delete(oldItems, i, i+1)
			return true
		})
	}
}

// contentKey ignores field order and scalar types, because marshaling a Kptfile
// can change both: "replicas: 5" in a configMap becomes "replicas: '5'".
func contentKey(node *yaml.Node) string {
	var parts []string
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i < len(node.Content); i += 2 {
			parts = append(parts, contentKey(node.Content[i])+":"+contentKey(node.Content[i+1]))
		}
		slices.Sort(parts)
		return "{" + strings.Join(parts, ",") + "}"
	case yaml.SequenceNode:
		for _, item := range node.Content {
			parts = append(parts, contentKey(item))
		}
		return "[" + strings.Join(parts, ",") + "]"
	default:
		return strconv.Quote(node.Value)
	}
}

// functionKey returns "" for items that are not functions, such as selectors.
func functionKey(node *yaml.Node) string {
	var fn kptfilev1.Function
	if err := node.Decode(&fn); err != nil || (fn.Image == "" && fn.Exec == "") {
		return ""
	}
	if fn.Name != "" {
		return "name:" + fn.Name
	}
	if fn.Exec != "" {
		return "exec:" + fn.Exec
	}
	return "image:" + imageMergeKey(fn.Image)
}
