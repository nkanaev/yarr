//go:build tools

package main

import (
	"os"

	"github.com/evanw/esbuild/pkg/api"
)

func main() {
	result := api.Build(api.BuildOptions{
		EntryPoints:       []string{"javascripts/main.tsx", "stylesheets/app.css"},
		Bundle:            true,
		Outdir:            "bundle",
		EntryNames:        "bundle",
		JSX:               api.JSXAutomatic,
		JSXImportSource:   "preact",
		Supported:         map[string]bool{"nesting": false},
		Target:            api.ES2020,
		Sourcemap:         api.SourceMapLinked,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		LogLevel:          api.LogLevelInfo,
		Write:             true,
	})
	if len(result.Errors) > 0 {
		os.Exit(1)
	}
}
