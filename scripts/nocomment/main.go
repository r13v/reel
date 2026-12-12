package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"strings"
)

var directives = []string{"//go:", "//nolint:", "//line "}

func main() {
	fset := token.NewFileSet()
	bad := false
	for _, path := range os.Args[1:] {
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		for _, group := range file.Comments {
			for _, c := range group.List {
				if !isDirective(c.Text) {
					fmt.Fprintf(os.Stderr, "%s: comment: %s\n", fset.Position(c.Pos()), firstLine(c.Text))
					bad = true
				}
			}
		}
	}
	if bad {
		os.Exit(1)
	}
}

func isDirective(text string) bool {
	for _, prefix := range directives {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}
