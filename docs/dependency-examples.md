# Dependency diffs before and after CRUMB

Each pair shows the input diff followed by CRUMB 1.4.0's collapsed view.
`▸` marks an expandable replacement. The other rows stay visible.
The samples are synthetic excerpts with shortened checksums. See
[the folding rules](folding.md#dependency-changes) for limitations.

Open the [example review](../examples/dependencies.crumb.diff) to expand
any preview or inspect the raw diff. Reproduce it without credentials.

```sh
crumb -no-cache -usage -diff examples/dependencies.crumb.diff > demo.diff
crumb-viewer demo.diff
```

- [JavaScript and TypeScript](#javascript-and-typescript)
- [Python](#python)
- [Go](#go)
- [Rust](#rust)
- [Java, Groovy and Kotlin](#java-groovy-and-kotlin)
- [C# and F#](#c-and-f)
- [Swift and Objective-C](#swift-and-objective-c)
- [Ruby](#ruby)
- [PHP](#php)
- [Dart](#dart)
- [Elixir](#elixir)
- [Nix and Terraform](#nix-and-terraform)

## JavaScript and TypeScript

[npm's lockfile format][npm] distinguishes the archive from the
installed package. When the package key stays visible, CRUMB shows the
indented `"version"` field below it. A changed install hook stays open.
[Yarn Classic][yarn] and modern Yarn show the selected versions. A change
to a requested range alone stays open.

[npm]: https://docs.npmjs.com/cli/v11/configuring-npm/package-lock-json/
[yarn]: https://classic.yarnpkg.com/lang/en/docs/yarn-lock/

### `package-lock.json`

```diff
   "node_modules/cli": {
-    "version": "1.0.0-linux-x64",
-    "resolved": "https://registry.npmjs.org/cli/-/cli-1.0.0-linux-x64.tgz",
-    "integrity": "sha512-abcd",
+    "version": "1.1.0-linux-arm64",
+    "resolved": "https://registry.npmjs.org/cli/-/cli-1.1.0-linux-arm64.tgz",
+    "integrity": "sha512-efgh",
+    "hasInstallScript": true,
     "license": "MIT"
   }
```

```text
   "node_modules/cli": {
▸    "version": "1.0.0-linux-x64 → 1.1.0-linux-arm64"
+    "hasInstallScript": true,
     "license": "MIT"
   }
```

### `npm-shrinkwrap.json`

```diff
   "dependencies": {
     "cache": {
-      "version": "3.1.0",
-      "integrity": "sha512-abc"
+      "version": "3.1.1",
+      "integrity": "sha512-def"
     }
   }
```

```text
   "dependencies": {
     "cache": {
▸      "version": "3.1.0 → 3.1.1"
     }
   }
```

### `package.json`

```diff
   "devDependencies": {
-    "esbuild": "^0.23.0",
-    "typescript": "~5.5.0"
+    "esbuild": "^0.24.0",
+    "typescript": "~5.6.0"
   }
```

```text
   "devDependencies": {
▸    "esbuild": "^0.23.0 → ^0.24.0"
     "typescript": "~5.5.0 → ~5.6.0"
   }
```

### `classic/yarn.lock`

```diff
-lib@^1:
-  version "1.2.0"
-  resolved "https://registry.yarnpkg.com/lib/-/lib-1.2.0.tgz#abc"
-  integrity sha512-abc
+lib@^2:
+  version "2.1.1"
+  resolved "https://registry.yarnpkg.com/lib/-/lib-2.1.1.tgz#def"
+  integrity sha512-def
```

```text
▸lib 1.2.0 → 2.1.1
```

### `modern/yarn.lock`

```diff
 "@team/api@npm:^1":
-  version: 1.0.0
-  resolution: "@team/api@npm:1.0.0"
-  checksum: 10c0/abc
+  version: 1.3.0
+  resolution: "@team/api@npm:1.3.0"
+  checksum: 10c0/def
   linkType: hard
```

```text
 "@team/api@npm:^1":
▸  @team/api 1.0.0 → 1.3.0
   linkType: hard
```

### `pnpm-lock.yaml`

```diff
 snapshots:
-  'ui@1.3.0(react@18.3.0)':
+  'ui@1.3.0(react@19.0.0)':
```

```text
 snapshots:
▸  ui@1.3.0(react@18.3.0) → 1.3.0(react@19.0.0)
```

### `bun.lock`

```diff
-    "cli": ["cli@1.0.0", "", {"cpu":"x64"}, "sha512-abc"],
+    "cli": ["cli@1.1.0", "", {"cpu":"arm64"}, "sha512-def"],
```

```text
▸    "cli": "1.0.0 {\"cpu\":\"x64\"} → 1.1.0 {\"cpu\":\"arm64\"}"
```

### `deno.json`

```diff
   "imports": {
-    "path": "jsr:@std/path@1.0.1"
+    "path": "jsr:@std/path@1.0.4"
   }
```

```text
   "imports": {
▸    "path": "jsr:@std/path@1.0.1 → jsr:@std/path@1.0.4"
   }
```

### `deno.jsonc`

```diff
   "imports": {
-    "lib": "npm:lib@^1.0"
+    "lib": "npm:lib@^2.0"
   }
```

```text
   "imports": {
▸    "lib": "npm:lib@^1.0 → npm:lib@^2.0"
   }
```

### `deno.lock`

```diff
   "jsr": {
-    "@std/path@1.0.1": {
-      "integrity": "abc"
+    "@std/path@1.0.4": {
+      "integrity": "def"
     }
   }
```

```text
   "jsr": {
▸    "@std/path": "1.0.1 → 1.0.4"
   }
```

## Python

[Requirement extras and environment markers][spec] affect installation.
In [pyproject.toml][pyproject], project metadata and tool settings stay
visible. For [uv.lock][uv], compare the version and the changed
[wheel tags][wheel]. The examples shorten the hashes and archive paths.

[spec]: https://packaging.python.org/specifications/dependency-specifiers/
[pyproject]: https://packaging.python.org/specifications/pyproject-toml/
[uv]: https://docs.astral.sh/uv/concepts/projects/layout/
[wheel]: https://peps.python.org/pep-0427/

### `pyproject.toml`

```diff
 [project]
-version = "4.0"
+version = "4.1"
 dependencies = [
-    "requests>=2.31,<3",
+    "requests>=2.32,<3",
 ]
 [tool.black]
-line-length = 80
+line-length = 88
```

```text
 [project]
-version = "4.0"
+version = "4.1"
 dependencies = [
▸    requests>=2.31,<3 → >=2.32,<3
 ]
 [tool.black]
-line-length = 80
+line-length = 88
```

### `groups/pyproject.toml`

```diff
 [dependency-groups]
-test = ["pytest~=7.0", "coverage"]
+test = ["pytest~=8.0", "coverage"]
```

```text
 [dependency-groups]
▸test = ["pytest~=7.0 → ~=8.0"]
```

### `poetry/pyproject.toml`

```diff
 [tool.poetry.group.test.dependencies]
-pytest = "^7.0"
+pytest = "^8.0"
```

```text
 [tool.poetry.group.test.dependencies]
▸pytest = "^7.0 → ^8.0"
```

### `requirements.txt`

```diff
-requests[socks]==2.31.0 --hash=sha256:abc
+requests[security]==2.32.0 --hash=sha256:def
```

```text
▸requests[socks]==2.31.0 → [security]==2.32.0
```

### `requirements-dev.in`

```diff
-backports>=4; python_version < '3.10'
+backports>=4; python_version < '3.11'
```

```text
▸backports>=4; python_version < '3.10' → >=4; python_version < '3.11'
```

### `uv.lock`

```diff
 [[package]]
 name = "x"
-version = "1"
+version = "2"
 source = { registry = "https://pypi.org/simple" }
 wheels = [
-{url="https://files.pythonhosted.org/x-1-py3-none-any.whl",hash="sha256:a"},
+{url="https://files.pythonhosted.org/x-2-py3-none-any.whl",hash="sha256:b"},
+{url="https://files.pythonhosted.org/x-2-py3-none-win32.whl",hash="sha256:c"},
 ]
```

```text
 [[package]]
 name = "x"
▸x = "1 → 2"
 + x py3-none-win32.whl
```

### `poetry.lock`

```diff
 [[package]]
 name = "click"
-version = "8.1.7"
+version = "8.1.8"
 files = [
-    {file = "click-8.1.7.tar.gz", hash = "sha256:abc"},
+    {file = "click-8.1.8.tar.gz", hash = "sha256:def"},
 ]
```

```text
 [[package]]
 name = "click"
▸click = "8.1.7 → 8.1.8"
```

### `pylock.toml`

```diff
 [[packages]]
 name = "click"
-version = "8.1.7"
+version = "8.1.8"
 marker = "python_version >= '3.9'"
```

```text
 [[packages]]
 name = "click"
▸click = "8.1.7 → 8.1.8"
 marker = "python_version >= '3.9'"
```

### `Pipfile`

```diff
 [dev-packages]
-mypy = "==1.10"
+mypy = "==1.11"
```

```text
 [dev-packages]
▸mypy = "==1.10 → ==1.11"
```

### `Pipfile.lock`

```diff
   "default": {
     "click": {
       "hashes": [
-        "sha256:aaa"
+        "sha256:bbb"
       ],
-      "version": "==8.1.7"
+      "version": "==8.1.8"
     }
   }
```

```text
   "default": {
     "click": {
▸      "click": "==8.1.7 → ==8.1.8"
     }
   }
```

### `setup.cfg`

```diff
 [options]
 install_requires =
-    packaging>=23.2
+    packaging>=24.1
```

```text
 [options]
 install_requires =
▸    packaging>=23.2 → >=24.1
```

## Go

[Go module checksums][gosum] cover the archive and the module file
separately. The paired change appears once. A lone `/go.mod` entry
keeps its suffix. A digest change at a fixed version stays open.

[gosum]: https://go.dev/ref/mod#go-sum-files

### `go.sum`

```diff
-example.org/data v1.2.0 h1:abc=
-example.org/data v1.2.0/go.mod h1:def=
+example.org/data v1.3.0 h1:ghi=
+example.org/data v1.3.0/go.mod h1:jkl=
```

```text
▸example.org/data v1.2.0 → v1.3.0
```

### `go.work.sum`

```diff
-example.org/old v1.0.0/go.mod h1:abc=
+example.org/new v2.0.0/go.mod h1:def=
```

```text
▸- example.org/old v1.0.0/go.mod
 + example.org/new v2.0.0/go.mod
```

### `go.mod`

```diff
 require (
-    example.org/data v1.2.0 // indirect
+    example.org/data v1.3.0
 )
```

```text
 require (
▸    example.org/data v1.2.0 // indirect → v1.3.0
 )
```

### `audit/go.sum`

```diff
-example.org/data v1.3.0 h1:abc=
+example.org/data v1.3.0 h1:xyz=
```

```text
-example.org/data v1.3.0 h1:abc=
+example.org/data v1.3.0 h1:xyz=
```

## Rust

[Cargo feature selection][cargo] can change independently of a version.

[cargo]: https://doc.rust-lang.org/cargo/reference/features.html

### `Cargo.toml`

```diff
 [dependencies]
-serde = { version = "1", features = ["std"] }
+serde = { version = "1", features = ["derive"] }
```

```text
 [dependencies]
▸serde = 1, features = ["std"] → 1, features = ["derive"]
```

### `Cargo.lock`

```diff
 [[package]]
 name = "serde"
-version = "1.0.200"
+version = "1.0.210"
 source = "registry+https://github.com/rust-lang/crates.io-index"
-checksum = "abc"
+checksum = "def"
```

```text
 [[package]]
 name = "serde"
▸serde = "1.0.200 → 1.0.210"
```

## Java, Groovy and Kotlin

[Maven coordinates][maven] distinguish modules by group and artifact.
Gradle configurations, classifiers and constraints remain visible.

[maven]: https://maven.apache.org/pom.html

### `pom.xml`

```diff
 <dependency>
   <groupId>org.example</groupId>
   <artifactId>http</artifactId>
-  <version>2.1</version>
+  <version>2.2</version>
   <scope>test</scope>
 </dependency>
```

```text
 <dependency>
   <groupId>org.example</groupId>
   <artifactId>http</artifactId>
▸  org.example:http:2.1 → 2.2
   <scope>test</scope>
 </dependency>
```

### `build.gradle`

```diff
-testImplementation 'org.example:lib:1.2.0'
+testImplementation 'org.example:lib:1.2.1'
```

```text
▸testImplementation org.example:lib:1.2.0 → 1.2.1
```

### `build.gradle.kts`

```diff
-implementation("org.example:lib:1.2.0:linux")
+implementation("org.example:lib:1.2.0:macos")
```

```text
▸implementation org.example:lib:1.2.0:linux → 1.2.0:macos
```

### `gradle.lockfile`

```diff
-org.example:lib:1.2.0=compileClasspath,runtimeClasspath
+org.example:lib:1.2.1=compileClasspath,runtimeClasspath
```

```text
▸org.example:lib:1.2.0 → 1.2.1=compileClasspath,runtimeClasspath
```

### `buildscript-gradle.lockfile`

```diff
-org.example:plugin:3.0=classpath
+org.example:plugin:3.1=classpath
```

```text
▸org.example:plugin:3.0 → 3.1=classpath
```

## C# and F#

NuGet distinguishes requested and resolved versions.
Complex references with asset filters stay open.

### `packages.lock.json`

```diff
     "net8.0": {
       "Example.Lib": {
         "type": "Direct",
-        "resolved": "2.1.0",
-        "contentHash": "abc"
+        "resolved": "2.2.0",
+        "contentHash": "def"
       }
     }
```

```text
     "net8.0": {
       "Example.Lib": {
         "type": "Direct",
▸        "Example.Lib": "2.1.0 → 2.2.0"
       }
     }
```

### `packages.config`

```diff
-  <package id="Example" version="2.1.0" targetFramework="net47" />
+  <package id="Example" version="2.2.0" targetFramework="net48" />
```

```text
▸  Example 2.1.0 net47 → 2.2.0 net48
```

### `App.csproj`

```diff
-<PackageReference Include="Example" Version="1.2.3" />
+<PackageReference Include="Example" Version="1.2.4" />
```

```text
▸Example 1.2.3 → 1.2.4
```

### `App.fsproj`

```diff
-<PackageReference Include="FSharp.Core" Version="8.0.0" />
+<PackageReference Include="FSharp.Core" Version="8.0.1" />
```

```text
▸FSharp.Core 8.0.0 → 8.0.1
```

## Swift and Objective-C

SwiftPM repository owners and version rules stay in the preview.
CocoaPods keeps the selected [subspec][pod].

[pod]: https://guides.cocoapods.org/syntax/podfile.html

### `Package.swift`

```diff
-.package(url: "https://github.com/org/tools.git", from: "1.0.0"),
+.package(url: "https://github.com/org/tools.git", exact: "1.2.0"),
```

```text
▸github.com/org/tools.git from: 1.0.0 → exact: 1.2.0
```

### `Package.resolved`

```diff
     {
       "identity": "tools",
       "state": {
-        "revision": "abc",
-        "version": "1.0.0"
+        "revision": "def",
+        "version": "1.2.0"
       }
     }
```

```text
     {
       "identity": "tools",
       "state": {
▸        "tools.revision": "abc → def"
         "tools": "1.0.0 → 1.2.0"
       }
     }
```

### `Podfile`

```diff
-pod 'Networking/Core', '~> 3.0'
+pod 'Networking/Core', '~> 3.1'
```

```text
▸pod Networking/Core ~> 3.0 → ~> 3.1
```

### `Podfile.lock`

```diff
-  - Networking/Core (3.0.0)
+  - Networking/Core (3.1.0)
```

```text
▸  Networking/Core (3.0.0) → (3.1.0)
```

## Ruby

The platform suffix can change even when the gem version stays fixed.

### `Gemfile`

```diff
-gem "rack", "~> 3.0"
+gem "rack", "~> 3.1"
```

```text
▸gem rack ~> 3.0 → ~> 3.1
```

### `Gemfile.lock`

```diff
-    nokogiri (1.16.0-x86_64-linux)
+    nokogiri (1.16.0-arm64-darwin)
```

```text
▸    nokogiri (1.16.0-x86_64-linux) → (1.16.0-arm64-darwin)
```

## PHP

[Composer constraints][composer] retain stability and version operators.

[composer]: https://getcomposer.org/doc/04-schema.md

### `composer.json`

```diff
   "require-dev": {
-    "vendor/test": "^2.0"
+    "vendor/test": "^3.0"
   }
```

```text
   "require-dev": {
▸    "vendor/test": "^2.0 → ^3.0"
   }
```

### `composer.lock`

```diff
     {
       "name": "vendor/test",
-      "version": "2.1.0",
+      "version": "3.0.0",
       "type": "library"
     }
```

```text
     {
       "name": "vendor/test",
▸      "vendor/test": "2.1.0 → 3.0.0"
       "type": "library"
     }
```

## Dart

[Dart sources][pub] can point at different repositories.
A changed source stays visible.

[pub]: https://dart.dev/tools/pub/dependencies

### `pubspec.yaml`

```diff
 dependencies:
-  http: ^1.1.0
+  http: ^1.2.0
```

```text
 dependencies:
▸  http: ^1.1.0 → ^1.2.0
```

### `pubspec.lock`

```diff
 packages:
   http:
     dependency: "direct main"
     description:
       name: http
-      sha256: abc
+      sha256: def
       url: "https://pub.dev"
     source: hosted
-    version: "1.1.0"
+    version: "1.2.0"
```

```text
 packages:
   http:
     dependency: "direct main"
     description:
       name: http
▸    http: 1.1.0 → 1.2.0
```

## Elixir

The Hex tuple retains its build tools, dependency list and repository.

### `mix.exs`

```diff
-{:jason, "~> 1.3"},
+{:jason, "~> 1.4"},
```

```text
▸:jason ~> 1.3 → ~> 1.4
```

### `mix.lock`

```diff
-  "jason": {:hex, :jason, "1.3.0", "aa", [:mix], [], "hexpm", "bb"},
+  "jason": {:hex, :jason, "1.4.0", "cc", [:mix], [], "hexpm", "dd"},
```

```text
▸  :jason 1.3.0 [:mix], [], "hexpm" → 1.4.0 [:mix], [], "hexpm"
```

## Nix and Terraform

Revisions remain visible in a Nix flake. Provider addresses identify the
source in a Terraform lockfile.

### `flake.lock`

```diff
     "nixpkgs": {
       "locked": {
-        "narHash": "sha256-abc",
+        "narHash": "sha256-def",
         "owner": "NixOS",
         "repo": "nixpkgs",
-        "rev": "abcdef12"
+        "rev": "fedcba98"
       }
     }
```

```text
     "nixpkgs": {
       "locked": {
▸        "nixpkgs": "abcdef12 → fedcba98"
       }
     }
```

### `.terraform.lock.hcl`

```diff
 provider "registry.terraform.io/hashicorp/random" {
-  version = "3.5.0"
+  version = "3.6.0"
   hashes = [
-    "zh:abcd",
+    "zh:efab",
   ]
 }
```

```text
 provider "registry.terraform.io/hashicorp/random" {
▸  registry.terraform.io/hashicorp/random = "3.5.0 → 3.6.0"
 }
```
