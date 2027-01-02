// Copyright 2021-2027 The kpt Authors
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

package apply

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"

	kptfilev1 "github.com/kptdev/kpt/api/kptfile/v1"
	"github.com/kptdev/kpt/internal/testutil"
	"github.com/kptdev/kpt/pkg/kptfile/kptfileutil"
	"github.com/kptdev/kpt/pkg/printer/fake"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	cmdtesting "k8s.io/kubectl/pkg/cmd/testing"
	"sigs.k8s.io/cli-utils/pkg/apply/event"
	"sigs.k8s.io/cli-utils/pkg/common"
	"sigs.k8s.io/cli-utils/pkg/inventory"
	"sigs.k8s.io/cli-utils/pkg/object"
	"sigs.k8s.io/cli-utils/pkg/printers"
)

func TestPrintEvents(t *testing.T) {
	for _, tc := range []struct {
		name     string
		strategy common.DryRunStrategy
		output   string
		banner   string
		prefix   string
	}{
		{"apply", common.DryRunNone, printers.EventsPrinter, "", ""},
		{"client dry-run", common.DryRunClient, printers.EventsPrinter, "Dry-run strategy: client\n", "[dry-run] "},
		{"server dry-run", common.DryRunServer, printers.EventsPrinter, "Dry-run strategy: server\n", "[dry-run] "},
		{"json dry-run", common.DryRunClient, printers.JSONPrinter, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			streams, _, stdout, stderr := genericclioptions.NewTestIOStreams()
			r := Runner{ioStreams: streams, output: tc.output}
			id := object.ObjMetadata{GroupKind: schema.GroupKind{Kind: "Pod"}, Name: "demo"}
			ch := make(chan event.Event, 1)
			ch <- event.Event{Type: event.ApplyType, ApplyEvent: event.ApplyEvent{Identifier: id, Status: event.ApplySuccessful}}
			close(ch)

			assert.NoError(t, r.printEvents(ch, tc.strategy))
			if tc.output == printers.JSONPrinter {
				assert.Empty(t, stderr.String())
				assert.NotEmpty(t, stdout.String())
				for line := range bytes.Lines(stdout.Bytes()) {
					assert.True(t, json.Valid(line), "invalid JSON event: %s", line)
				}
				return
			}
			assert.Empty(t, stdout.String())
			assert.Equal(t, tc.banner+tc.prefix+"pod/demo apply successful\n"+
				tc.prefix+"apply result: 1 attempted, 1 successful, 0 skipped, 0 failed\n", stderr.String())
		})
	}
}

func TestDryRunEventWriter(t *testing.T) {
	var out bytes.Buffer
	w := dryRunEventWriter{out: &out}
	for _, part := range []string{"first ", "line\nsecond line\n"} {
		n, err := w.Write([]byte(part))
		assert.NoError(t, err)
		assert.Equal(t, len(part), n)
	}
	assert.Equal(t, "[dry-run] first line\n[dry-run] second line\n", out.String())
}

func TestDryRunEventWriterErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
		want  int
	}{
		{"prefix", 0, 0},
		{"partial event", len("[dry-run] ab"), 2},
		{"second prefix", len("[dry-run] abc\n"), 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := dryRunEventWriter{out: &limitedWriter{remaining: tc.limit}}
			n, err := w.Write([]byte("abc\ndef\n"))
			assert.ErrorIs(t, err, io.ErrShortWrite)
			assert.Equal(t, tc.want, n, "only event bytes count toward the caller's write")
		})
	}
}

type limitedWriter struct{ remaining int }

func (w *limitedWriter) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return w.remaining, io.ErrShortWrite
	}
	w.remaining -= len(p)
	return len(p), nil
}

func TestCheckNamespaceExistsWithClient(t *testing.T) {
	testCases := map[string]struct {
		namespace      string
		existingNs     string
		expectedErrMsg string
	}{
		"namespace exists": {
			namespace:  "my-ns",
			existingNs: "my-ns",
		},
		"namespace does not exist": {
			namespace:      "missing-ns",
			existingNs:     "other-ns",
			expectedErrMsg: `inventory namespace "missing-ns" does not exist`,
		},
		"empty namespace defaults to default and exists": {
			namespace:  "",
			existingNs: "default",
		},
		"empty namespace defaults to default but default missing": {
			namespace:      "",
			existingNs:     "other-ns",
			expectedErrMsg: `inventory namespace "default" does not exist`,
		},
	}

	for tn, tc := range testCases {
		t.Run(tn, func(t *testing.T) {
			clientset := k8sfake.NewSimpleClientset(&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: tc.existingNs},
			})
			err := checkNamespaceExists(clientset, tc.namespace)
			if tc.expectedErrMsg != "" {
				assert.EqualError(t, err, tc.expectedErrMsg)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestCmd(t *testing.T) {
	testCases := map[string]struct {
		args              []string
		namespace         string
		inventory         *kptfilev1.Inventory
		applyCallbackFunc func(*testing.T, *Runner, inventory.Info)
		expectedErrorMsg  string
	}{
		"invalid inventory policy": {
			args: []string{
				"--inventory-policy", "noSuchPolicy",
			},
			namespace: "testns",
			applyCallbackFunc: func(t *testing.T, _ *Runner, _ inventory.Info) {
				t.FailNow()
			},
			expectedErrorMsg: "inventory policy must be one of strict, adopt",
		},
		"invalid status policy": {
			args: []string{
				"--status-policy", "noSuchPolicy",
			},
			namespace: "testns",
			applyCallbackFunc: func(t *testing.T, _ *Runner, _ inventory.Info) {
				t.FailNow()
			},
			expectedErrorMsg: "status policy must be one of none, all",
		},
		"invalid output format": {
			args: []string{
				"--output", "foo",
			},
			namespace: "testns",
			applyCallbackFunc: func(t *testing.T, _ *Runner, _ inventory.Info) {
				t.FailNow()
			},
			expectedErrorMsg: "unknown output type \"foo\"",
		},
		"fetches the correct inventory information from the Kptfile": {
			args: []string{
				"--inventory-policy", "adopt",
				"--output", "events",
			},
			inventory: &kptfilev1.Inventory{
				Namespace:   "my-ns",
				Name:        "my-name",
				InventoryID: "my-inv-id",
			},
			namespace: "testns",
			applyCallbackFunc: func(t *testing.T, _ *Runner, inv inventory.Info) {
				assert.Equal(t, "my-ns", inv.Namespace())
				assert.Equal(t, "my-name", inv.Name())
				assert.Equal(t, "my-inv-id", inv.ID())
			},
		},
		"install-resource-group flag defaults to true": {
			args: []string{},
			inventory: &kptfilev1.Inventory{
				Namespace:   "my-ns",
				Name:        "my-name",
				InventoryID: "my-inv-id",
			},
			namespace: "testns",
			applyCallbackFunc: func(t *testing.T, r *Runner, _ inventory.Info) {
				assert.True(t, r.installCRD)
			},
		},
		"install-resource-group flag defaults to false when dry-run": {
			args: []string{
				"--dry-run",
			},
			inventory: &kptfilev1.Inventory{
				Namespace:   "my-ns",
				Name:        "my-name",
				InventoryID: "my-inv-id",
			},
			namespace: "testns",
			applyCallbackFunc: func(t *testing.T, r *Runner, _ inventory.Info) {
				assert.True(t, r.dryRun)
				assert.False(t, r.installCRD)
			},
			expectedErrorMsg: "type ResourceGroup not found",
		},
		"install-resource-group flag remains true with dry-run if explicitly set": {
			args: []string{
				"--dry-run",
				"--install-resource-group",
			},
			inventory: &kptfilev1.Inventory{
				Namespace:   "my-ns",
				Name:        "my-name",
				InventoryID: "my-inv-id",
			},
			namespace: "testns",
			applyCallbackFunc: func(t *testing.T, r *Runner, _ inventory.Info) {
				assert.True(t, r.dryRun)
				assert.True(t, r.installCRD)
			},
		},
	}

	for tn, tc := range testCases {
		t.Run(tn, func(t *testing.T) {
			tf := cmdtesting.NewTestFactory().WithNamespace(tc.namespace)
			defer tf.Cleanup()
			ioStreams, _, _, _ := genericclioptions.NewTestIOStreams() //nolint:dogsled

			w, clean := testutil.SetupWorkspace(t)
			defer clean()
			kf := kptfileutil.DefaultKptfile(filepath.Base(w.WorkspaceDirectory))
			kf.Inventory = tc.inventory
			testutil.AddKptfileToWorkspace(t, w, kf)

			revert := testutil.Chdir(t, w.WorkspaceDirectory)
			defer revert()

			runner := NewRunner(fake.CtxWithDefaultPrinter(), tf, ioStreams, false)
			runner.Command.SetArgs(tc.args)
			runner.namespaceChecker = func(_ string) error { return nil }
			runner.applyRunner = func(_ *Runner, inv inventory.Info,
				_ []*unstructured.Unstructured, _ common.DryRunStrategy) error {
				tc.applyCallbackFunc(t, runner, inv)
				return nil
			}
			err := runner.Command.Execute()

			// Check if there should be an error
			if tc.expectedErrorMsg != "" {
				if !assert.Error(t, err) {
					t.FailNow()
				}
				assert.Contains(t, err.Error(), tc.expectedErrorMsg)
				return
			}
			assert.NoError(t, err)
		})
	}
}
