// Copyright 2022, 2025-2026 The kpt Authors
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

package kptops

import (
	"context"
	"fmt"
	"io"
	"os"

	fnresultv1 "github.com/kptdev/kpt/api/fnresult/v1"
	kptfilev1 "github.com/kptdev/kpt/api/kptfile/v1"
	"github.com/kptdev/kpt/api/runneroptions"
	"github.com/kptdev/kpt/pkg/fn"
	"github.com/kptdev/kpt/pkg/lib/pkg"
	"github.com/kptdev/kpt/pkg/printer"
	"k8s.io/klog/v2"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

// NewStatusRenderer returns a renderer that reports the structured pipeline status.
func NewStatusRenderer(runnerOptions runneroptions.RunnerOptions) fn.StatusRenderer {
	return &renderer{runnerOptions: runnerOptions}
}

// NewRenderer returns a renderer that reports a flat list of function results.
//
// Deprecated: use NewStatusRenderer to retain pipeline step details.
func NewRenderer(runnerOptions runneroptions.RunnerOptions) fn.Renderer {
	return &renderer{runnerOptions: runnerOptions}
}

type renderer struct {
	runnerOptions runneroptions.RunnerOptions
}

func (r *renderer) RenderWithStatus(ctx context.Context, pkg filesys.FileSystem, opts fn.RenderOptions) (*kptfilev1.RenderStatus, error) {
	rr := r.executor(pkg, opts)
	hctx := &hydrationContext{}
	_, err := rr.execute(printer.WithContext(ctx, &packagePrinter{}), hctx)
	return buildRenderStatus(hctx, err), err
}

func (r *renderer) Render(ctx context.Context, pkg filesys.FileSystem, opts fn.RenderOptions) (*fnresultv1.ResultList, error) {
	rr := r.executor(pkg, opts)
	return rr.Execute(printer.WithContext(ctx, &packagePrinter{}))
}

func (r *renderer) executor(pkg filesys.FileSystem, opts fn.RenderOptions) *Renderer {
	// TODO: deal with this
	// if opts.DisplayName != "" && r.runnerOptions.RootDisplayName == "" { //nolint:staticcheck // SA1019
	//	 r.runnerOptions.RootDisplayName = opts.DisplayName //nolint:staticcheck // SA1019
	// }

	return &Renderer{
		PkgPath:       opts.PkgPath,
		Runtime:       opts.Runtime,
		FileSystem:    pkg,
		RunnerOptions: r.runnerOptions,
	}
}

type packagePrinter struct{}

var _ printer.Printer = &packagePrinter{}

const (
	packagePrefixFormat = "Package %q:"
	logDepth            = 2
)

func (p *packagePrinter) PrintPackage(pkg *pkg.Pkg, _ bool) {
	p.printfDepth(logDepth, packagePrefixFormat, pkg.DisplayPath)
}

func (p *packagePrinter) Printf(format string, args ...any) {
	p.printfDepth(logDepth, format, args...)
}

func (p *packagePrinter) printfDepth(depth int, format string, args ...any) {
	klog.InfofDepth(depth, format, args...)
}

func (p *packagePrinter) OptPrintf(opt *printer.Options, format string, args ...any) {
	if opt == nil {
		p.Printf(format, args...)
		return
	}
	var prefix string
	switch {
	case opt.PkgDisplayName != "":
		prefix = fmt.Sprintf(packagePrefixFormat, opt.PkgDisplayName)
	case !opt.PkgDisplayPath.Empty():
		prefix = fmt.Sprintf(packagePrefixFormat, string(opt.PkgDisplayPath))
	case !opt.PkgPath.Empty():
		prefix = fmt.Sprintf(packagePrefixFormat, string(opt.PkgPath))
	}
	p.printfDepth(logDepth, prefix+format, args...)
}

func (p *packagePrinter) OutStream() io.Writer {
	return os.Stdout
}

func (p *packagePrinter) ErrStream() io.Writer {
	return os.Stderr
}
