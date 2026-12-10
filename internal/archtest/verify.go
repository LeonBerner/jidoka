package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/ship"
)

// checkFormalChecks reports each folder under ship.VerifyDir whose SKILL.md does not parse as
// jidoka verify parses it, and each path a check covers that git does not track, or whose symbol
// is not a top-level declaration of its Go file. A cover that is gone would never drift, so the
// check would stop running on the code it was written for. The rule reads sync_commit only for
// its form: CI's shallow clone has no older commit to look up.
func checkFormalChecks(files map[string][]byte) []string {
	var problems []string
	folders := map[string]bool{}
	for name := range files {
		if relative, ok := strings.CutPrefix(name, ship.VerifyDir+"/"); ok && strings.Contains(relative, "/") {
			folders[strings.SplitN(relative, "/", 2)[0]] = true
		}
	}
	for _, folder := range sortedKeys(folders) {
		skill := ship.VerifyDir + "/" + folder + "/SKILL.md"
		content, ok := files[skill]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s/%s has no SKILL.md: a formal check is a skill", ship.VerifyDir, folder))
			continue
		}
		check, err := ship.ParseFormalCheck(folder, string(content))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", skill, err))
			continue
		}
		for _, cover := range check.Covers {
			if problem := checkCovered(files, cover); problem != "" {
				problems = append(problems, fmt.Sprintf("%s covers %s: %s", skill, cover, problem))
			}
		}
	}
	return problems
}

// checkCovered says what is wrong with one cover, or "": a file or folder git does not track, a
// symbol outside a Go file, or a symbol that is no top-level declaration of its Go file.
func checkCovered(files map[string][]byte, cover ship.Cover) string {
	content, tracked := files[cover.Path]
	for name := range files {
		tracked = tracked || strings.HasPrefix(name, cover.Path+"/")
	}
	switch {
	case !tracked:
		return "git does not track it"
	case cover.Symbol == "":
		return ""
	case path.Ext(cover.Path) != ".go":
		return "only a Go file has declarations to name after #"
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), cover.Path, content, parser.SkipObjectResolution)
	if err != nil {
		return err.Error()
	}
	if !declares(parsed, cover.Symbol) {
		return fmt.Sprintf("%s declares no %s at its top level", cover.Path, cover.Symbol)
	}
	return ""
}

// declares reports whether a Go file declares symbol at its top level: a function, a method as
// Type.Method or Method, a type, a constant or a variable.
func declares(file *ast.File, symbol string) bool {
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			if declaration.Name.Name == symbol || receiverOf(declaration)+"."+declaration.Name.Name == symbol {
				return true
			}
		case *ast.GenDecl:
			for _, spec := range declaration.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if spec.Name.Name == symbol {
						return true
					}
				case *ast.ValueSpec:
					if slices.ContainsFunc(spec.Names, func(name *ast.Ident) bool { return name.Name == symbol }) {
						return true
					}
				}
			}
		}
	}
	return false
}

// receiverOf names the type a method is declared on, or "" for a function.
func receiverOf(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return ""
	}
	receiver := function.Recv.List[0].Type
	for {
		switch typed := receiver.(type) {
		case *ast.StarExpr:
			receiver = typed.X
		case *ast.IndexExpr:
			receiver = typed.X
		case *ast.IndexListExpr:
			receiver = typed.X
		case *ast.Ident:
			return typed.Name
		default:
			return ""
		}
	}
}
