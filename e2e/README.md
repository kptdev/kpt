# End-to-end testing of kpt

## kpt live e2e tests

The Go suite in `live_test.go` runs fixtures from `testdata/live-apply`.
It requires Docker, kind and kubectl. The suite creates a cluster named
`live-e2e-test` with a temporary kubeconfig and removes it after the tests.

In order to run all the tests for live apply, there is a make target
```sh
make test-live-apply
```

It is possible to run a single test by specifying the name of the test case:
```sh
make test-live-apply T=crd-and-cr
```

#### Structure of a test case

Each test case is a folder directly under `testdata/live-apply`. In the root
of each test case folder there must be a `config.yaml` file that provides the
configuration of the test case (like whether a clean cluster is required and
the expected output). The package that will be applied with `kpt live apply` is
provided in the `resources` folder.

#### Configuration options

These are the configuration options available in the `config.yaml` file:
 * `exitCode`: Defines the expected exit code after running the kpt live command. Defaults to 0.
 * `stdErr`: Defines the expected output to stdErr after running the command. Defaults to "".
 * `stdOut`: Defines the expected output to stdOut after running the command. Defaults to "".
 * `inventory`: Defines the expected inventory after running the command.
 * `parallel` allows a test to run concurrently with other namespace-scoped tests.
 * `noResourceGroup` starts a serial test without the ResourceGroup CRD.
 * `kptArgs`: Defines the arguments that will be used with executing the kpt live command.

### Sequential scenarios

Run `make test-live-apply T=scenarios` to exercise the live package lifecycle.
The `steps` list in [the scenario fixture](testdata/live-apply/scenarios/config.yaml)
runs in order in a temporary copy of `resources`. Each step takes a `command`
array. Use `kpt` or `kubectl` to run the CLI, or `read`, `copy` and `symlink`
to inspect and prepare files. Use `stdin` for an input file and `as` to impersonate
a Kubernetes user for one command.

The runner checks `exitCode` (zero by default) and combined output. Use
`contains` and `excludes` for substrings or `output` for the full event sequence.
Within a phase, resource events can arrive in any order.
