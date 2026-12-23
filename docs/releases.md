# Install a CRUMB release

Download one package and `SHA256SUMS` from the same
[GitHub release](https://github.com/dense-analysis/crumb/releases).
Each package includes `crumb`, `crumb-viewer` and their shared grammars.
Use Git to review changes in a repository. The
[evaluator](evaluation.md) is a separate build.

| System | Intel or AMD 64-bit | ARM64 |
| --- | --- | --- |
| Debian or Ubuntu | `_amd64.deb` | `_arm64.deb` |
| Fedora or RHEL | `.x86_64.rpm` | `.aarch64.rpm` |
| Other Linux | `_linux_amd64.tar.gz` | `_linux_arm64.tar.gz` |
| macOS | `_darwin_amd64.tar.gz` | `_darwin_arm64.tar.gz` |
| Windows | `_windows_amd64.zip` | `_windows_arm64.zip` |

Use `arm64` for Apple silicon. The examples below use version `1.0.0`.
Substitute the name of the file you downloaded.

## Check the download

On Linux, run this in the download directory and check that your package
appears with `OK`.

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

On macOS, compare the output of `shasum -a 256 FILE` with the entry for
your file in `SHA256SUMS`. In PowerShell, use
`Get-FileHash FILE -Algorithm SHA256`. The checksums detect corruption.
The release packages are unsigned.

## Install a Linux package

On Debian or Ubuntu, use APT to install the local file and its dependencies.

```sh
sudo apt install ./crumb_1.0.0_amd64.deb
```

On Fedora or RHEL, use DNF.

```sh
sudo dnf install ./crumb-1.0.0-1.x86_64.rpm
```

Both packages install the bundle under `/usr/lib/crumb` and link the
commands into `/usr/bin`. To upgrade, install the newer local file.
There is no package repository for automatic updates.

## Install a portable archive

Extract the whole archive and put its directory on your `PATH`. For example,
on a Mac with Apple silicon, run these commands in the download directory.

```sh
mkdir -p "$HOME/.local/opt"
tar -xzf crumb_1.0.0_darwin_arm64.tar.gz -C "$HOME/.local/opt"
export PATH="$HOME/.local/opt/crumb_1.0.0_darwin_arm64:$PATH"
```

Add the `export` line to your shell profile to keep it for new sessions.
On Windows, use **Extract All** and add the directory containing
`crumb.exe` and `crumb-viewer.exe` to your user `Path`.

Keep the `crumb-grammars-*` directory beside both executables.
You can now [choose a model](../README.md#choose-a-model) or open a
[shared review](viewers.md).

## Publish a release

Pick an unused version with three decimal components and no leading zeros.
Run this once from the checkout, substituting your version.

```sh
go run ./tools/build -set-version 1.3.0
```

This updates `internal/version/VERSION`, the Codex, Claude Code and
OpenCode manifests and the marketplace launcher. Both commands embed
that version for `-version`. The MCP server reports it during discovery.
CI checks the generated files, and packaging rejects a different tag.

Commit the changes, then tag that commit and push the tag. Wait for the
release assets before merging the same version into the marketplace's
`main` branch so new installs can fetch their bundle immediately.

```sh
git tag -a 1.3.0 -m "CRUMB 1.3.0"
git push origin refs/tags/1.3.0
```

The [release workflow](../.github/workflows/release.yml) accepts tags like
`1.0.0` and `1.10.2`. Branch pushes, moved or deleted tags, `v1.0.0` and
prerelease tags such as `1.0.0-rc.1` do not publish releases.

GitHub Actions runs [CI](testing.md#continuous-integration) and builds the
packages from the tagged commit. Only the publishing job has write access.
It checks the downloaded assets and the tag's commit before creating a
GitHub release with generated notes. It uses the built-in GitHub token.

The package job caches Go modules and build outputs across all six
targets. Changes to the Go module files, build tool or release workflow
on `main` run packaging and its tests to populate the default branch
cache. Tags can restore [that cache][cache] on subsequent releases.

[cache]: https://docs.github.com/actions/reference/dependency-caching-reference

The `_source.tar.gz` asset contains the committed tree, vendored Go packages
and the pinned upstream sources of the copyleft grammars. All binary
packages include the notices from the
[compact build](testing.md#build-a-compact-release) and licences from Go
and the vendored packages.

## Test release packaging

Use a clean checkout on Linux with Go, Git, curl, tar and gzip. Choose a
new output directory. The build downloads the pinned nFPM tool and the
upstream grammar archives. It reads the source tree from `HEAD` for the
source archive and builds the commands from the working tree.

```sh
go run ./tools/build -release "$(cat internal/version/VERSION)" -out bin/dist
CRUMB_TEST_RELEASE="$PWD/bin/dist" go test -count=1 -v ./tools/build
(cd bin/dist && sha256sum crumb* > SHA256SUMS)
```

The package test uses `dpkg-deb`, `rpmkeys`, `tar` and `unzip`. It unpacks
every portable archive and checks the grammars and the OS and architecture
recorded in both commands. It runs an offline review through the extracted
native Debian package's command links. These steps leave Git tags and
GitHub unchanged.
