// Copyright 2019-2027 The kpt Authors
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

package get

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	kptfilev1 "github.com/kptdev/kpt/api/kptfile/v1"
	docs "github.com/kptdev/kpt/internal/docs/generated/pkgdocs"
	"github.com/kptdev/kpt/pkg/lib/errors"
	"github.com/kptdev/kpt/pkg/lib/pkg"
	argsutil "github.com/kptdev/kpt/pkg/lib/util/args"
	"github.com/kptdev/kpt/pkg/lib/util/cmdutil"
	"github.com/kptdev/kpt/pkg/lib/util/get"
	"github.com/kptdev/kpt/pkg/lib/util/parse"
	pathutil "github.com/kptdev/kpt/pkg/lib/util/path"
	"github.com/spf13/cobra"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

// NewRunner returns a command runner
func NewRunner(ctx context.Context, parent string) *Runner {
	r := &Runner{
		ctx: ctx,
	}
	c := &cobra.Command{
		Use:        "get REPO_URI[.git]/PKG_PATH[@VERSION] [LOCAL_DEST_DIRECTORY]",
		Args:       cobra.MinimumNArgs(1),
		Short:      docs.GetShort,
		Long:       docs.GetShort + "\n" + docs.GetLong,
		Example:    docs.GetExamples,
		RunE:       r.runE,
		PreRunE:    r.preRunE,
		SuggestFor: []string{"clone", "cp", "fetch"},
	}
	cmdutil.FixDocs("kpt", parent, c)
	r.Command = c
	c.Flags().StringVar(&r.strategy, "strategy", string(kptfilev1.ResourceMerge),
		"update strategy that should be used when updating this package -- must be one of: "+
			strings.Join(kptfilev1.UpdateStrategiesAsStrings(), ","))
	c.Flags().BoolVar(&r.isDeploymentInstance, "for-deployment", false,
		"(Experimental) indicates if this package will be deployed to a cluster.")
	c.Flags().BoolVarP(&r.force, "force", "f", false,
		"overwrite the local destination directory if it already exists and is not the same package.")
	c.Flags().BoolVarP(&r.createParents, "create-parents", "p", false,
		"create parent directories if they do not exist.")
	c.Flags().BoolVar(&r.keepPath, "keep-path", false,
		"preserve the upstream package path when no destination is specified.")
	_ = c.RegisterFlagCompletionFunc("strategy", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return kptfilev1.UpdateStrategiesAsStrings(), cobra.ShellCompDirectiveDefault
	})
	return r
}

func NewCommand(ctx context.Context, parent string) *cobra.Command {
	return NewRunner(ctx, parent).Command
}

// Runner contains the run function
type Runner struct {
	ctx                  context.Context
	Get                  get.Command
	Command              *cobra.Command
	strategy             string
	isDeploymentInstance bool
	force                bool
	createParents        bool
	keepPath             bool
	keepPathDest         string
}

func (r *Runner) preRunE(_ *cobra.Command, args []string) error {
	const op errors.Op = "cmdget.preRunE"
	// Track if destination was explicitly provided
	explicitDest := len(args) > 1
	r.keepPathDest = ""
	if len(args) == 1 {
		args = append(args, pkg.CurDir)
	} else if filepath.Clean(args[1]) != "." {
		_, err := os.Lstat(args[1])
		if err == nil || os.IsExist(err) {
			resolvedPath, err := argsutil.ResolveSymlink(r.ctx, args[1])
			if err != nil {
				return errors.E(op, err)
			}
			args[1] = resolvedPath
		}
	}
	if r.createParents && len(args) > 1 {
		parent := filepath.Dir(args[1])
		if _, err := os.Stat(parent); os.IsNotExist(err) {
			if err := os.MkdirAll(parent, 0755); err != nil {
				return errors.E(op, err)
			}
		}
	}
	// With --keep-path, skip the parser's default destination and its
	// existence check against just the last directory in the package path.
	t, err := parse.GitParseArgs(r.ctx, args, explicitDest || r.keepPath)
	if err != nil {
		return errors.E(op, err)
	}
	if r.keepPath && !explicitDest {
		t.Destination, err = upstreamDestination(t.Git)
		if err != nil {
			return errors.E(op, err)
		}
		r.keepPathDest = t.Destination
	}

	r.Get.Git = &t.Git
	absDestPath, _, err := pathutil.ResolveAbsAndRelPaths(t.Destination)
	if err != nil {
		return err
	}

	p, err := pkg.New(filesys.FileSystemOrOnDisk{}, absDestPath)
	if err != nil {
		return errors.E(op, kptfilev1.UniquePath(t.Destination), err)
	}
	r.Get.Destination = string(p.UniquePath)

	strategy, err := kptfilev1.ToUpdateStrategy(r.strategy)
	if err != nil {
		return err
	}
	r.Get.UpdateStrategy = strategy
	r.Get.IsDeploymentInstance = r.isDeploymentInstance
	r.Get.Force = r.force
	return nil
}

func upstreamDestination(git kptfilev1.Git) (string, error) {
	dest := strings.TrimPrefix(filepath.FromSlash(git.Directory), string(filepath.Separator))
	if dest == "" {
		dest = filepath.Base(git.Repo)
	}
	if !filepath.IsLocal(dest) {
		return "", fmt.Errorf("invalid package path %q", dest)
	}
	dest = filepath.Clean(dest)

	// An inferred destination must be new and stay under the working directory,
	// even if an existing parent is a symlink.
	root, err := os.OpenRoot(pkg.CurDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return dest, checkDestination(root, dest)
}

func checkDestination(root *os.Root, dest string) error {
	if _, err := root.Lstat(dest); err == nil {
		return fmt.Errorf("destination directory %q already exists", dest)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Fetch away from the inferred parents. They can change during the download,
// so create them and publish the package through the working directory root.
func (r *Runner) getWithPath() error {
	root, err := os.OpenRoot(pkg.CurDir)
	if err != nil {
		return err
	}
	defer root.Close()
	stage, err := os.MkdirTemp(pkg.CurDir, ".kpt-get-*")
	if err != nil {
		return err
	}
	defer func() { _ = root.RemoveAll(stage) }()

	dest := r.keepPathDest
	staged := filepath.Join(stage, filepath.Base(dest))
	cmd := r.Get
	cmd.Destination, err = filepath.Abs(staged)
	if err != nil {
		return err
	}
	if err := cmd.Run(r.ctx); err != nil {
		return err
	}
	if err := root.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	if err := checkDestination(root, dest); err != nil {
		return err
	}
	return root.Rename(staged, dest)
}

func (r *Runner) runE(_ *cobra.Command, _ []string) error {
	const op errors.Op = "cmdget.runE"
	var err error
	if r.keepPathDest != "" {
		err = r.getWithPath()
	} else {
		err = r.Get.Run(r.ctx)
	}
	if err != nil {
		return errors.E(op, kptfilev1.UniquePath(r.Get.Destination), err)
	}

	return nil
}
