// Package apidump writes the OpenAPI document this server actually serves.
//
// That document is the single input the web UI's TypeScript client is generated
// from, so dumping it straight out of the same registration the server runs is
// what keeps the client honest.
package apidump

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/api/h"
)

// Defaults used by this repository's generate chain.
const (
	DefaultOut = "ui/openapi.huma.json"
	DefaultDir = "."
)

// Run builds the router the server builds and writes the document it serves to
// out. dir is the directory the document reports as the default location.
func Run(out, dir string) error {
	router := gin.New()
	api := humagin.New(router, h.NewConfig("PineCode UI API", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(contractimpl.Deps{Directory: dir}))

	doc := api.OpenAPI()
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal document: %w", err)
	}
	body = append(body, '\n')
	if err := os.WriteFile(out, body, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", out, err)
	}

	operations := 0
	for _, item := range doc.Paths {
		operations += countOperations(item)
	}
	schemas := 0
	if doc.Components != nil && doc.Components.Schemas != nil {
		schemas = len(doc.Components.Schemas.Map())
	}
	fmt.Printf("wrote %s: %d paths, %d operations, %d schemas\n", out, len(doc.Paths), operations, schemas)
	return nil
}

// countOperations counts the HTTP methods declared on one path item.
func countOperations(item *huma.PathItem) int {
	if item == nil {
		return 0
	}
	n := 0
	for _, op := range []*huma.Operation{
		item.Get, item.Put, item.Post, item.Delete, item.Options,
		item.Head, item.Patch, item.Trace,
	} {
		if op != nil {
			n++
		}
	}
	return n
}
