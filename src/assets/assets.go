//go:build debug

package assets

import (
	"html/template"
	"io/fs"
	"log"
	"os"

	"github.com/evanw/esbuild/pkg/api"
)

const rootDir = "src/assets"

func init() {
	options := api.BuildOptions{
		EntryPoints:       []string{rootDir + "/javascripts/main.tsx", rootDir + "/stylesheets/app.css"},
		Bundle:            true,
		Outdir:            rootDir + "/bundle",
		EntryNames:        "bundle",
		JSX:               api.JSXAutomatic,
		JSXImportSource:   "preact",
		Supported:         map[string]bool{"nesting": false},
		Define:            map[string]string{"process.env.NODE_ENV": "\"development\""},
		Target:            api.ES2020,
		Sourcemap:         api.SourceMapLinked,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		LogLevel:          api.LogLevelInfo,
		Write:             true,
	}

	ctx, err := api.Context(options)
	if err != nil {
		log.Printf("assets: %v", err)
		return
	}

	if result := ctx.Rebuild(); len(result.Errors) > 0 {
		log.Printf("assets: initial build failed")
	}

	if err := ctx.Watch(api.WatchOptions{}); err != nil {
		log.Printf("assets: watch: %v", err)
	}
}

func Templates() *template.Template {
	return template.Must(template.ParseGlob(rootDir + "/templates/*.html"))
}

func StaticFS() fs.FS {
	return os.DirFS(rootDir + "/bundle")
}
