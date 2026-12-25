// Copyright 2019,2026 The kpt Authors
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
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	kptfilev1 "github.com/kptdev/kpt/api/kptfile/v1"
	docs "github.com/kptdev/kpt/internal/docs/generated/pkgdocs"
	"github.com/kptdev/kpt/pkg/lib/errors"
	"github.com/kptdev/kpt/pkg/lib/pkg"
	"github.com/kptdev/kpt/pkg/lib/update"
	argsutil "github.com/kptdev/kpt/pkg/lib/util/args"
	"github.com/kptdev/kpt/pkg/lib/util/cmdutil"
	pathutil "github.com/kptdev/kpt/pkg/lib/util/path"
	"github.com/spf13/cobra"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

// NewRunner returns a command runner.
func NewRunner(ctx context.Context, parent string) *Runner {
	r := &Runner{
		ctx: ctx,
	}
	c := &cobra.Command{
		Use:        "update [PKG_PATH@VERSION] [flags]",
		Short:      docs.UpdateShort,
		Long:       docs.UpdateShort + "\n" + docs.UpdateLong,
		Example:    docs.UpdateExamples,
		RunE:       r.runE,
		Args:       cobra.MaximumNArgs(1),
		PreRunE:    r.preRunE,
		SuggestFor: []string{"rebase", "replace"},
	}

	c.Flags().StringVar(&r.strategy, "strategy", "",
		"override the Kptfile strategy for this and future updates. Defaults to resource-merge "+
			"if the Kptfile has no strategy. Must be one of: "+
			strings.Join(kptfilev1.UpdateStrategiesAsStrings(), ","))
	_ = c.RegisterFlagCompletionFunc("strategy", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return kptfilev1.UpdateStrategiesAsStrings(), cobra.ShellCompDirectiveDefault
	})
	c.Flags().BoolVar(&r.preserveNulls, "preserve-nulls", false,
		"keep null fields (null, ~, or an empty value) in the local package or upstream "+
			"during resource-merge instead of deleting them. This will change the default for the package.\n\n"+
			"EXPERIMENTAL: Behavior and naming are subject to change.")
	cmdutil.FixDocs("kpt", parent, c)
	r.Command = c
	return r
}

func NewCommand(ctx context.Context, parent string) *cobra.Command {
	return NewRunner(ctx, parent).Command
}

// Runner contains the run function.
// TODO, support listing versions
type Runner struct {
	ctx context.Context

	strategy      string
	preserveNulls bool

	Update  update.Command
	Command *cobra.Command
}

func (r *Runner) preRunE(cmd *cobra.Command, args []string) error {
	const op errors.Op = "cmdupdate.preRunE"
	if len(args) == 0 {
		args = append(args, pkg.CurDir)
	}
	if cmd.Flags().Changed("strategy") {
		r.Update.Strategy = cmp.Or(kptfilev1.UpdateStrategyType(r.strategy), kptfilev1.ResourceMerge)
	}
	if cmd.Flags().Changed("preserve-nulls") {
		r.Update.PreserveNulls = &r.preserveNulls
	}

	parts := strings.Split(args[0], "@")
	if len(parts) > 2 {
		return errors.E(op, errors.InvalidParam, fmt.Errorf("at most 1 version permitted"))
	}

	resolvedPath, err := argsutil.ResolveSymlink(r.ctx, parts[0])
	if err != nil {
		return err
	}
	absResolvedPath, _, err := pathutil.ResolveAbsAndRelPaths(resolvedPath)
	if err != nil {
		return err
	}
	p, err := pkg.New(filesys.FileSystemOrOnDisk{}, absResolvedPath)
	if err != nil {
		return errors.E(op, err)
	}

	r.Update.Pkg = p

	// TODO: Make sure we handle this in a centralized library and do
	// this consistently across all commands.
	relPath, err := resolveRelPath(p.UniquePath)
	if err != nil {
		return errors.E(op, p.UniquePath, err)
	}
	if strings.HasPrefix(relPath, pkg.ParentDir) {
		return errors.E(op, p.UniquePath, fmt.Errorf("package path must be under current working directory"))
	}

	if len(parts) > 1 {
		r.Update.Ref = parts[1]
	}
	return nil
}

func (r *Runner) runE(_ *cobra.Command, _ []string) error {
	const op errors.Op = "cmdupdate.runE"
	if r.Update.Strategy == "" {
		kf, err := r.Update.Pkg.Kptfile()
		if err != nil {
			return errors.E(op, r.Update.Pkg.UniquePath, err)
		}
		if kf.Upstream != nil && kf.Upstream.UpdateStrategy == "" {
			r.Update.Strategy = kptfilev1.ResourceMerge
		}
	}
	if err := r.Update.Run(r.ctx); err != nil {
		return errors.E(op, r.Update.Pkg.UniquePath, err)
	}

	return nil
}

func resolveRelPath(path kptfilev1.UniquePath) (string, error) {
	const op errors.Op = "cmdupdate.resolveRelPath"
	cwd, err := os.Getwd()
	if err != nil {
		return "", errors.E(op, errors.IO,
			fmt.Errorf("error looking up current working directory: %w", err))
	}

	relPath, err := filepath.Rel(cwd, path.String())
	if err != nil {
		return "", errors.E(op, errors.IO,
			fmt.Errorf("error resolving the relative path: %w", err))
	}
	return relPath, nil
}
