package syntax

import "strings"

// Languages without overrides use their grammar's standard delimited lists and filename mappings.
var byName = map[string]rules{
	"ada":           adaRules,
	"apex":          apexRules,
	"arduino":       arduinoRules,
	"asm":           asmRules,
	"astro":         astroRules,
	"awk":           awkRules,
	"bash":          bashRules,
	"c":             cRules,
	"c_sharp":       csharpRules,
	"cairo":         cairoRules,
	"clojure":       clojureRules,
	"cmake":         cmakeRules,
	"cobol":         cobolRules,
	"commonlisp":    commonlispRules,
	"coq":           coqRules,
	"cpp":           cppRules,
	"crystal":       crystalRules,
	"css":           cssRules,
	"csv":           csvRules,
	"cuda":          cudaRules,
	"cue":           cueRules,
	"d":             dRules,
	"dart":          dartRules,
	"diff":          diffRules,
	"dockerfile":    dockerfileRules,
	"elisp":         elispRules,
	"elixir":        elixirRules,
	"elm":           elmRules,
	"erlang":        erlangRules,
	"fennel":        fennelRules,
	"fish":          fishRules,
	"fortran":       fortranRules,
	"fortran_fixed": fixedFortranRules,
	"fsharp":        fsharpRules,
	"gdscript":      gdscriptRules,
	"gitattributes": gitattributesRules,
	"gitignore":     gitignoreRules,
	"gleam":         gleamRules,
	"glsl":          glslRules,
	"go":            goRules,
	"gomod":         gomodRules,
	"graphql":       graphqlRules,
	"groovy":        groovyRules,
	"hare":          hareRules,
	"haskell":       haskellRules,
	"haxe":          haxeRules,
	"hcl":           hclRules,
	"hlsl":          hlslRules,
	"html":          htmlRules,
	"http":          httpRules,
	"ini":           iniRules,
	"janet":         janetRules,
	"java":          javaRules,
	"javascript":    javascriptRules,
	"jinja2":        jinja2Rules,
	"json":          jsonRules,
	"json5":         json5Rules,
	"jsonnet":       jsonnetRules,
	"julia":         juliaRules,
	"kotlin":        kotlinRules,
	"less":          lessRules,
	"lua":           luaRules,
	"luau":          luauRules,
	"make":          makeRules,
	"markdown":      markdownRules,
	"matlab":        matlabRules,
	"meson":         mesonRules,
	"mojo":          mojoRules,
	"nginx":         nginxRules,
	"nim":           nimRules,
	"nix":           nixRules,
	"nushell":       nushellRules,
	"objc":          objcRules,
	"ocaml":         ocamlRules,
	"odin":          odinRules,
	"pascal":        pascalRules,
	"perl":          perlRules,
	"php":           phpRules,
	"powershell":    powershellRules,
	"prolog":        prologRules,
	"proto":         protoRules,
	"puppet":        puppetRules,
	"purescript":    purescriptRules,
	"python":        pythonRules,
	"r":             rRules,
	"racket":        racketRules,
	"rst":           rstRules,
	"ruby":          rubyRules,
	"rust":          rustRules,
	"scala":         scalaRules,
	"scheme":        schemeRules,
	"scss":          scssRules,
	"solidity":      solidityRules,
	"sql":           sqlRules,
	"starlark":      starlarkRules,
	"svelte":        svelteRules,
	"swift":         swiftRules,
	"tcl":           tclRules,
	"thrift":        thriftRules,
	"toml":          tomlRules,
	"tsx":           tsxRules,
	"typescript":    typescriptRules,
	"v":             vRules,
	"verilog":       verilogRules,
	"vhdl":          vhdlRules,
	"visual_basic":  visualBasicRules,
	"vue":           vueRules,
	"wat":           watRules,
	"wgsl":          wgslRules,
	"xml":           xmlRules,
	"yaml":          yamlRules,
	"zig":           zigRules,
}

var aliases = indexAliases()

// indexAliases merges the filename overrides declared by individual languages.
func indexAliases() map[string]string {
	index := make(map[string]string)
	for name, r := range byName {
		for _, alias := range r.aliases {
			if index[alias] != "" {
				panic("duplicate syntax alias: " + alias)
			}
			index[alias] = name
		}
	}
	return index
}

// fileRule matches exact filenames and compound extensions before shorter suffixes.
func fileRule(base string) string {
	if dockerVariant(base) {
		return "dockerfile"
	}
	for {
		if alias := aliases[base]; alias != "" {
			return alias
		}
		if len(base) == 0 {
			return ""
		}
		next := strings.IndexByte(base[1:], '.')
		if next < 0 {
			return ""
		}
		base = base[next+1:]
	}
}
