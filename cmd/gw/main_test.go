package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

func TestServeHasNoDockerClient(t *testing.T) {
	path := filepath.Join("main.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundServe, foundWorker := false, false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "main" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			for _, stmt := range sw.Body.List {
				cc := stmt.(*ast.CaseClause)
				for _, expr := range cc.List {
					lit, ok := expr.(*ast.BasicLit)
					if !ok {
						continue
					}
					if lit.Value == `"serve"` {
						foundServe = true
						if containsDockerFactory(cc.Body) {
							t.Error("serve branch constructs a Docker client")
						}
					}
					if lit.Value == `"worker"` {
						foundWorker = true
						if !containsDockerFactory(cc.Body) {
							t.Error("worker branch does not construct its Docker runner")
						}
					}
				}
			}
			return true
		})
	}
	if !foundServe || !foundWorker {
		t.Fatal("serve/worker subcommand wiring was not found")
	}
}

func containsDockerFactory(nodes []ast.Stmt) bool {
	found := false
	for _, n := range nodes {
		ast.Inspect(n, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name == "NewFromEnv" {
				found = true
			}
			return true
		})
	}
	return found
}
