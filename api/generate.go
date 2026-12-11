// Package api holds the exported REST API contract, openapi.json.
//
// Regenerate it after changing an operation:
//
//	go generate ./api
package api

//go:generate go run ../cmd/envark-server openapi -o openapi.json
