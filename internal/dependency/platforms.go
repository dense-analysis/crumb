package dependency

import (
	"regexp"
	"strings"
)

var gradleModule = regexp.MustCompile(`^([\w.-]+:[\w.-]+):([^=\s]+)=([\w.,-]+)$`)
var gradleCall = regexp.MustCompile(`^([\w]+)\(?\s*["']([\w.-]+:[\w.-]+):([\w+.:@-]+)["']\)?$`)
var mavenField = regexp.MustCompile(`^<(groupId|artifactId|version)>([\w.+-]+)</([A-Za-z]+)>$`)
var nugetReference = regexp.MustCompile(`^<(?:PackageReference Include|PackageVersion Include|package id)="([\w.-]+)" [Vv]ersion="([\w.+*-]+)"(?: targetFramework="([\w.-]+)")?\s*/>$`)

// gradleLock preserves the configuration set for each locked coordinate.
func gradleLock(raw string) []item {
	m := gradleModule.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(coordinate, m[1], m[2]+"="+m[3])
}

// gradleLine preserves the configuration, classifier and extension of a simple declaration.
func gradleLine(raw string) []item {
	m := gradleCall.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(coordinate, m[1]+" "+m[2], m[3])
}

// mavenScanner matches literal versions only within explicit dependency elements.
func mavenScanner() scanner {
	group, artifact := "", ""
	active := false
	return func(raw string) []item {
		line := strings.TrimSpace(raw)
		if line == "<dependency>" || line == "</dependency>" {
			group, artifact, active = "", "", line == "<dependency>"
		}
		m := mavenField.FindStringSubmatch(line)
		if !active || m == nil || m[1] != m[3] {
			return nil
		}
		switch m[1] {
		case "groupId":
			group = m[2]
		case "artifactId":
			artifact = m[2]
		case "version":
			return mavenVersion(group, artifact, m[2])
		}
		return nil
	}
}

// mavenVersion requires a full Maven coordinate before labeling the version.
func mavenVersion(group, artifact, v string) []item {
	if group != "" && artifact != "" {
		return pin(coordinate, group+":"+artifact, v)
	}
	return nil
}

// nugetLine accepts uncomplicated references without asset or condition attributes.
func nugetLine(raw string) []item {
	m := nugetReference.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(plain, m[1], strings.TrimSpace(m[2]+" "+m[3]))
}

var rubyDeclaration = regexp.MustCompile(`^(gem|pod)\s+["']([\w./-]+)["'],\s*["']([~<>= .\w-]+)["']$`)
var rubySpec = regexp.MustCompile(`^(- )?([\w./-]+) \(([~<>= .\w,-]+)\)(:|!)?(?: sha256=[a-f0-9]+)?$`)
var mixDeclaration = regexp.MustCompile(`^\{:([\w]+),\s*"([~<>= .\w-]+)"\},?$`)
var hexPackage = regexp.MustCompile(`^"([\w]+)": \{:hex, :([\w]+), "([^"]+)", "[0-9a-f]+", (\[.*\], \[.*\], "[\w.-]+"), "[0-9a-f]+"\},?$`)

// rubyLine recognizes simple Gemfile and Podfile declarations without options.
func rubyLine(raw string) []item {
	m := rubyDeclaration.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(plain, m[1]+" "+m[2], m[3])
}

// rubyLock retains subspecs, platform suffixes, constraints and source flags.
func rubyLock(raw string) []item {
	m := rubySpec.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(plain, m[2], "("+m[3]+")"+m[4])
}

// mixLine reads a literal Hex constraint without options.
func mixLine(raw string) []item {
	m := mixDeclaration.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(plain, ":"+m[1], m[2])
}

// hexLine removes two digests but retains managers, dependencies and repository.
func hexLine(raw string) []item {
	m := hexPackage.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil || m[1] != m[2] || !safeVersion(m[3]) {
		return nil
	}
	return pin(plain, ":"+m[1], m[3]+" "+m[4])
}

// pubScanner separates Dart package versions from SDK and other project settings.
func pubScanner() scanner {
	section, name := "", ""
	return func(raw string) []item {
		line := strings.TrimSpace(raw)
		key, v, _ := strings.Cut(line, ":")
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch indent(raw) {
		case 0:
			section, name = key, ""
		case 2:
			if section == "packages" {
				name = key
			}
			return pubDeclaration(section, key, v)
		case 4:
			if key == "version" && safeVersion(v) {
				return attribute(yamlPair, name, version, v)
			}
		case 6:
			if key == "sha256" {
				return attribute(yamlPair, name, digest, "sha256")
			}
		}
		return nil
	}
}

// pubDeclaration limits Dart constraints to dependency sections.
func pubDeclaration(section, key, v string) []item {
	switch section {
	case "dependencies", "dev_dependencies", "dependency_overrides":
		if safeVersion(v) {
			return pin(yamlPair, key, v)
		}
	}
	return nil
}

var swiftPackage = regexp.MustCompile(`^\.package\(url: "https://([\w.-]+/[\w./-]+)", (from|exact|branch|revision): "([\w./+-]+)"\),?$`)

// swiftLine preserves repository owners, pins and the SwiftPM requirement rule.
func swiftLine(raw string) []item {
	m := swiftPackage.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(plain, m[1], m[2]+": "+m[3])
}

var providerBlock = regexp.MustCompile(`^provider "([\w./-]+)" \{$`)

// terraformScanner recognizes locked provider versions and their platform hashes.
func terraformScanner() scanner {
	name := ""
	hashes := false
	return func(raw string) []item {
		line := strings.TrimSpace(raw)
		if m := providerBlock.FindStringSubmatch(line); m != nil {
			name = m[1]
			return attribute(tomlPair, name, metadata, "")
		}
		switch line {
		case "}":
			name = ""
		case "hashes = [":
			hashes = true
		case "]":
			hashes = false
		}
		if hashes {
			return terraformHash(name, line)
		}
		key, value, _ := strings.Cut(line, "=")
		if v, ok := quoted(strings.TrimSpace(value)); ok && strings.TrimSpace(key) == "version" && safeVersion(v) {
			return attribute(tomlPair, name, version, v)
		}
		return nil
	}
}

// terraformHash distinguishes zipped provider hashes from content hashes.
func terraformHash(name, line string) []item {
	if strings.HasPrefix(line, `"h1:`) || strings.HasPrefix(line, `"zh:`) {
		return attribute(tomlPair, name, digest, line[1:3])
	}
	return nil
}
