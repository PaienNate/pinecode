// Command dumpopenapi writes the OpenAPI document the Go server actually
// serves for the frontend contract.
//
// This is the document the TypeScript client is generated from (heyapi), so it
// is the second half of the loop: ui/openapi.json defines the shapes, the Go
// contract serves them, and this dumps what is served so the client can be
// regenerated from the truth rather than from the hand-maintained file.
//
//	go run ./cmd/dumpopenapi -out ui/openapi.huma.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/api/h"
)

func main() {
	var (
		out = flag.String("out", "ui/openapi.huma.json", "file to write the document to")
		dir = flag.String("dir", ".", "directory reported as the default location")
	)
	flag.Parse()

	router := gin.New()
	api := humagin.New(router, h.NewConfig("PineCode UI API", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(contractimpl.Deps{Directory: *dir}))

	doc := api.OpenAPI()
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fail("marshal document: %v", err)
	}
	body = append(body, '\n')
	if err := os.WriteFile(*out, body, 0o644); err != nil {
		fail("write %s: %v", *out, err)
	}

	operations := 0
	for _, item := range doc.Paths {
		operations += countOperations(item)
	}
	schemas := 0
	if doc.Components != nil && doc.Components.Schemas != nil {
		schemas = len(doc.Components.Schemas.Map())
	}
	fmt.Printf("wrote %s: %d paths, %d operations, %d schemas\n",
		*out, len(doc.Paths), operations, schemas)
}

// countOperations counts the HTTP methods declared on one path item.
func countOperations(item *huma.PathItem) int {
	if item == nil {
		return 0
	}
	fields := []*huma.Operation{
		item.Get, item.Put, item.Post, item.Delete, item.Options,
		item.Head, item.Patch, item.Trace,
	}
	n := 0
	for _, op := range fields {
		if op != nil {
			n++
		}
	}
	return n
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "dumpopenapi: "+format+"\n", args...)
	os.Exit(1)
}
