package scanner

import (
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const composePreview = "androidx.compose.ui.tooling.preview.Preview"
const composeComposable = "androidx.compose.runtime.Composable"

type kotlinToken struct {
	text           string
	line, from, to int
}

// Tokenize rather than matching annotation-shaped text inside comments, string
// literals or annotation arguments. Kotlin block comments can be nested.
func kotlinTokens(source string) []kotlinToken {
	var tokens []kotlinToken
	line := 1
	for i := 0; i < len(source); {
		start, firstLine := i, line
		switch {
		case strings.HasPrefix(source[i:], "//"):
			for i < len(source) && source[i] != '\n' {
				i++
			}
			continue
		case strings.HasPrefix(source[i:], "/*"):
			i += 2
			depth := 1
			for i < len(source) && depth > 0 {
				switch {
				case strings.HasPrefix(source[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(source[i:], "*/"):
					depth--
					i += 2
				default:
					if source[i] == '\n' {
						line++
					}
					i++
				}
			}
			continue
		case strings.HasPrefix(source[i:], `"""`):
			i += 3
			for i < len(source) && !strings.HasPrefix(source[i:], `"""`) {
				if source[i] == '\n' {
					line++
				}
				i++
			}
			i = min(len(source), i+3)
		case source[i] == '"' || source[i] == '\'' || source[i] == '`':
			quote := source[i]
			i++
			for i < len(source) {
				c := source[i]
				i++
				if c == '\n' {
					line++
				}
				if c == quote {
					break
				}
				if c == '\\' && quote != '`' && i < len(source) {
					i++
				}
			}
		default:
			r, size := utf8.DecodeRuneInString(source[i:])
			if unicode.IsSpace(r) {
				if r == '\n' {
					line++
				}
				i += size
				continue
			}
			i += size
			if unicode.IsLetter(r) || r == '_' || unicode.IsDigit(r) {
				for i < len(source) {
					r, size = utf8.DecodeRuneInString(source[i:])
					if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
						break
					}
					i += size
				}
			}
		}
		tokens = append(tokens, kotlinToken{source[start:i], firstLine, start, i})
	}
	return tokens
}

type kotlinAnnotation struct {
	name   string
	line   int
	params map[string]string
}
type kotlinDeclaration struct {
	name        string
	annotation  bool
	annotations []kotlinAnnotation
}
type kotlinFile struct {
	path, module, pkg string
	imports           map[string]string
	stars             []string
	declarations      []kotlinDeclaration
}
type annotationDefinition struct {
	file        *kotlinFile
	annotations []kotlinAnnotation
}

func qualifiedName(tokens []kotlinToken, i int) (string, int) {
	if i >= len(tokens) {
		return "", i
	}
	name := tokens[i].text
	i++
	for i+1 < len(tokens) && tokens[i].text == "." {
		name += "." + tokens[i+1].text
		i += 2
	}
	return name, i
}

func readAnnotation(tokens []kotlinToken, i int, source string) (kotlinAnnotation, int) {
	a := kotlinAnnotation{line: tokens[i].line}
	a.name, i = qualifiedName(tokens, i+1)
	if i < len(tokens) && tokens[i].text == ":" {
		// Use-site annotations (e.g. @file:JvmName) do not annotate functions.
		a.name = ""
		_, i = qualifiedName(tokens, i+1)
	}
	if i < len(tokens) && tokens[i].text == "(" {
		start, depth := i+1, 1
		i++
		for i < len(tokens) && depth > 0 {
			if tokens[i].text == "(" {
				depth++
			}
			if tokens[i].text == ")" {
				depth--
			}
			if depth == 0 {
				break
			}
			i++
		}
		a.params = annotationParams(tokens[start:i], source)
		if i < len(tokens) {
			i++
		}
	}
	return a, i
}

func annotationParams(tokens []kotlinToken, source string) map[string]string {
	params := make(map[string]string)
	start, depth := 0, 0
	for i := 0; i <= len(tokens); i++ {
		if i == len(tokens) || (tokens[i].text == "," && depth == 0) {
			if i-start >= 3 && tokens[start+1].text == "=" {
				value := strings.TrimSpace(source[tokens[start+2].from:tokens[i-1].to])
				if unquoted, err := strconv.Unquote(value); err == nil {
					value = unquoted
				}
				params[tokens[start].text] = value
			}
			start = i + 1
			continue
		}
		switch tokens[i].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
	}
	return params
}

func readKotlinFile(path, module string) *kotlinFile {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	source := string(data)
	tokens := kotlinTokens(source)
	f := &kotlinFile{path: path, module: module, imports: make(map[string]string)}
	var pending []kotlinAnnotation
	for i := 0; i < len(tokens); {
		switch tokens[i].text {
		case "package":
			f.pkg, i = qualifiedName(tokens, i+1)
		case "import":
			var name string
			name, i = qualifiedName(tokens, i+1)
			if strings.HasSuffix(name, ".*") {
				f.stars = append(f.stars, strings.TrimSuffix(name, ".*"))
			} else {
				alias := name[strings.LastIndex(name, ".")+1:]
				if i+1 < len(tokens) && tokens[i].text == "as" {
					alias = tokens[i+1].text
					i += 2
				}
				f.imports[alias] = name
			}
		case "@":
			var a kotlinAnnotation
			a, i = readAnnotation(tokens, i, source)
			if a.name != "" {
				pending = append(pending, a)
			}
		case "annotation":
			if i+2 < len(tokens) && tokens[i+1].text == "class" {
				f.declarations = append(f.declarations, kotlinDeclaration{name: tokens[i+2].text, annotation: true, annotations: pending})
				pending = nil
				i += 3
			} else {
				pending = nil
				i++
			}
		case "fun":
			if i+2 < len(tokens) && tokens[i+2].text == "(" {
				f.declarations = append(f.declarations, kotlinDeclaration{name: tokens[i+1].text, annotations: pending})
			}
			pending = nil
			i++
		case "public", "private", "internal", "protected", "expect", "actual", "inline", "suspend", "tailrec", "operator", "infix", "external":
			i++
		default:
			pending = nil
			i++
		}
	}
	return f
}

func annotationIndex(files []*kotlinFile) map[string]annotationDefinition {
	index := make(map[string]annotationDefinition)
	for _, file := range files {
		for _, declaration := range file.declarations {
			if declaration.annotation {
				name := declaration.name
				if file.pkg != "" {
					name = file.pkg + "." + name
				}
				index[name] = annotationDefinition{file, declaration.annotations}
			}
		}
	}
	return index
}

func (f *kotlinFile) annotationName(name string, index map[string]annotationDefinition) string {
	first, rest, _ := strings.Cut(name, ".")
	if imported, ok := f.imports[first]; ok {
		if rest != "" {
			imported += "." + rest
		}
		return imported
	}
	local := name
	if f.pkg != "" {
		local = f.pkg + "." + name
	}
	if _, ok := index[local]; ok {
		return local
	}
	if strings.Contains(name, ".") {
		return name
	}
	resolved := ""
	for _, pkg := range f.stars {
		candidate := pkg + "." + name
		_, exists := index[candidate]
		if exists || candidate == composePreview || candidate == composeComposable {
			if resolved != "" && resolved != candidate {
				return ""
			} // ambiguous imports
			resolved = candidate
		}
	}
	if resolved != "" {
		return resolved
	}
	// Retain support for lightweight snippets with omitted Compose imports.
	if name == "Preview" {
		return composePreview
	}
	if name == "Composable" {
		return composeComposable
	}
	return local
}

func (f *kotlinFile) expand(a kotlinAnnotation, index map[string]annotationDefinition, visiting map[string]bool) []kotlinAnnotation {
	name := f.annotationName(a.name, index)
	if name == composePreview {
		return []kotlinAnnotation{a}
	}
	if visiting[name] {
		return nil
	}
	definition, ok := index[name]
	if !ok {
		return nil
	}
	visiting[name] = true
	var previews []kotlinAnnotation
	for _, child := range definition.annotations {
		previews = append(previews, definition.file.expand(child, index, visiting)...)
	}
	delete(visiting, name)
	return previews
}

func (f *kotlinFile) previews(index map[string]annotationDefinition) ([]PreviewFunc, int) {
	var previews []PreviewFunc
	count := 0
	for _, declaration := range f.declarations {
		if declaration.annotation {
			continue
		}
		composable := false
		for _, annotation := range declaration.annotations {
			if f.annotationName(annotation.name, index) == composeComposable {
				composable = true
			}
			for _, preview := range f.expand(annotation, index, make(map[string]bool)) {
				composable = true
				fqn := jvmClassName(f.path) + "." + declaration.name
				if f.pkg != "" {
					fqn = f.pkg + "." + fqn
				}
				previews = append(previews, PreviewFunc{Package: f.pkg, FunctionName: declaration.name, FQN: fqn, FilePath: f.path, LineNumber: annotation.line, PreviewName: preview.params["name"], Params: preview.params, Module: f.module})
			}
		}
		if composable {
			count++
		}
	}
	return previews, count
}
