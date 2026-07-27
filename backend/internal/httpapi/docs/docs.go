// Package docs serves the API reference.
//
// The OpenAPI document is embedded in the binary, so the docs ship with the
// service and cannot drift away from the deployment they describe. Scalar
// renders it in the browser.
package docs

import (
	_ "embed"
	"html/template"
	"strings"
)

//go:embed openapi.yaml
var openAPISpec string

// Spec returns the raw OpenAPI document.
func Spec() string { return openAPISpec }

// pageTemplate renders the Scalar reference. Scalar is loaded from a CDN and
// pointed at this service's own spec endpoint, so the two can never disagree.
var pageTemplate = template.Must(template.New("docs").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="robots" content="noindex, nofollow">
  <title>{{.Title}}</title>
  <style>
    body { margin: 0; background: #14100d; }
  </style>
</head>
<body>
  <script id="api-reference" data-url="{{.SpecURL}}"></script>
  <script>
    // Match the dashboard's darkroom palette so the docs do not feel bolted on.
    document.getElementById("api-reference").dataset.configuration = JSON.stringify({
      theme: "none",
      darkMode: true,
      hideDarkModeToggle: true,
      customCss: ` + "`" + `
        :root {
          --scalar-font: ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
          --scalar-font-code: ui-monospace, "SF Mono", "Cascadia Mono", Menlo, Consolas, monospace;
        }
        .dark-mode {
          --scalar-background-1: #14100d;
          --scalar-background-2: #1c1713;
          --scalar-background-3: #241d18;
          --scalar-border-color: #322920;
          --scalar-color-1: #efe7db;
          --scalar-color-2: #9a8f82;
          --scalar-color-3: #6b6259;
          --scalar-color-accent: #e39b3c;
          --scalar-background-accent: rgba(227, 155, 60, 0.12);
        }
        .dark-mode .sidebar {
          --scalar-sidebar-background-1: #1c1713;
          --scalar-sidebar-color-1: #efe7db;
          --scalar-sidebar-color-2: #9a8f82;
          --scalar-sidebar-border-color: #322920;
          --scalar-sidebar-item-hover-color: #e39b3c;
          --scalar-sidebar-item-active-background: rgba(227, 155, 60, 0.12);
          --scalar-sidebar-color-active: #e39b3c;
          --scalar-sidebar-search-background: #14100d;
          --scalar-sidebar-search-border-color: #322920;
        }
      ` + "`" + `,
    });
  </script>
  <script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference"></script>
</body>
</html>`))

// PageData parameterises the reference page.
type PageData struct {
	Title   string
	SpecURL string
}

// Page renders the Scalar HTML for the given spec URL.
func Page(specURL string) (string, error) {
	var out strings.Builder
	err := pageTemplate.Execute(&out, PageData{
		Title:   "Simplify Cloudreve Uploader API",
		SpecURL: specURL,
	})
	if err != nil {
		return "", err
	}
	return out.String(), nil
}
