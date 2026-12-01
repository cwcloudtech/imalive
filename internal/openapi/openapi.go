// Package openapi builds the OpenAPI 3.0 document dynamically from the live
// chi router (chi.Walk over its registered routes), like cwclock-api, so it
// can never drift out of sync with the API. The bodies are reflected from the
// Go structs the handlers marshal (see handlers.EndpointDocs).
package openapi

import (
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
)

type Spec struct {
	OpenAPI string              `json:"openapi"`
	Info    Info                `json:"info"`
	Paths   map[string]PathItem `json:"paths"`
}

type Info struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// PathItem maps an HTTP method (lowercase) to its operation.
type PathItem map[string]Operation

type Operation struct {
	Summary     string              `json:"summary,omitempty"`
	OperationID string              `json:"operationId,omitempty"`
	Tags        []string            `json:"tags,omitempty"`
	Parameters  []Parameter         `json:"parameters,omitempty"`
	RequestBody *RequestBody        `json:"requestBody,omitempty"`
	Responses   map[string]Response `json:"responses"`
}

type Parameter struct {
	Name        string  `json:"name"`
	In          string  `json:"in"`
	Required    bool    `json:"required"`
	Description string  `json:"description,omitempty"`
	Schema      *Schema `json:"schema"`
}

// Param is one query or header parameter. Type defaults to "string".
type Param struct {
	Name        string
	Required    bool
	Type        string
	Description string
}

// EndpointDoc is the hand-maintained part of a route the router walk cannot
// derive: its tag, the request body struct, the query / header parameters,
// and the bodies it answers with. Every schema is reflected from the struct.
type EndpointDoc struct {
	Tag     string
	Summary string
	Body    reflect.Type
	Query   []Param
	Header  []Param

	// Answer is the 200 body (application/json unless AnswerContentType says
	// otherwise, e.g. text/plain for the Prometheus exposition).
	Answer            reflect.Type
	AnswerDescription string
	AnswerContentType string
	// Failure is an error body, documented under FailureStatus ("default"
	// when empty).
	Failure            reflect.Type
	FailureDescription string
	FailureStatus      string
}

type RequestBody struct {
	Required bool                 `json:"required,omitempty"`
	Content  map[string]MediaType `json:"content"`
}

type MediaType struct {
	Schema *Schema `json:"schema,omitempty"`
}

// Schema is a (subset of) JSON Schema.
type Schema struct {
	Type       string             `json:"type,omitempty"`
	Format     string             `json:"format,omitempty"`
	Nullable   bool               `json:"nullable,omitempty"`
	Properties map[string]*Schema `json:"properties,omitempty"`
	Items      *Schema            `json:"items,omitempty"`
}

type Header struct {
	Description string  `json:"description,omitempty"`
	Schema      *Schema `json:"schema"`
}

type Response struct {
	Description string               `json:"description"`
	Headers     map[string]Header    `json:"headers,omitempty"`
	Content     map[string]MediaType `json:"content,omitempty"`
}

var pathParam = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)

var opIDCleaner = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// Generate walks every route registered on r (except the ones in skip) and
// describes it as an OpenAPI operation. commonHeaders are added to every
// response (e.g. the correlation id) and commonParams to every operation.
func Generate(r chi.Router, info Info, docs map[string]EndpointDoc, skip map[string]bool, commonParams []Param, commonHeaders map[string]Header) Spec {
	paths := map[string]PathItem{}

	_ = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if skip[route] {
			return nil
		}
		item, ok := paths[route]
		if !ok {
			item = PathItem{}
			paths[route] = item
		}

		var params []Parameter
		for _, m := range pathParam.FindAllStringSubmatch(route, -1) {
			params = append(params, Parameter{Name: m[1], In: "path", Required: true, Schema: &Schema{Type: "string"}})
		}

		op := Operation{
			Summary:     method + " " + route,
			OperationID: strings.Trim(strings.ToLower(method)+"_"+opIDCleaner.ReplaceAllString(route, "_"), "_"),
			Tags:        []string{tagFor(route)},
			Parameters:  params,
			Responses:   map[string]Response{"200": {Description: "OK", Headers: commonHeaders}},
		}
		doc, hasDoc := docs[method+" "+route]
		for _, p := range append(append([]Param{}, commonParams...), doc.Header...) {
			op.Parameters = append(op.Parameters, param("header", p))
		}
		if hasDoc {
			if doc.Tag != "" {
				op.Tags = []string{doc.Tag}
			}
			if doc.Summary != "" {
				op.Summary = doc.Summary
			}
			for _, q := range doc.Query {
				op.Parameters = append(op.Parameters, param("query", q))
			}
			if doc.Body != nil {
				op.RequestBody = &RequestBody{
					Required: true,
					Content:  map[string]MediaType{"application/json": {Schema: SchemaOf(doc.Body)}},
				}
			}
			if doc.Answer != nil {
				op.Responses["200"] = Response{
					Description: describedOr(doc.AnswerDescription, "OK"),
					Headers:     commonHeaders,
					Content:     map[string]MediaType{describedOr(doc.AnswerContentType, "application/json"): {Schema: SchemaOf(doc.Answer)}},
				}
			}
			if doc.Failure != nil {
				op.Responses[describedOr(doc.FailureStatus, "default")] = Response{
					Description: describedOr(doc.FailureDescription, "Error"),
					Headers:     commonHeaders,
					Content:     map[string]MediaType{"application/json": {Schema: SchemaOf(doc.Failure)}},
				}
			}
		}

		item[strings.ToLower(method)] = op
		return nil
	})

	return Spec{OpenAPI: "3.0.3", Info: info, Paths: paths}
}

func param(in string, p Param) Parameter {
	t := p.Type
	if t == "" {
		t = "string"
	}
	return Parameter{Name: p.Name, In: in, Required: p.Required, Description: p.Description, Schema: &Schema{Type: t}}
}

// tagFor groups routes by the first path segment after /v1.
func tagFor(route string) string {
	segments := strings.Split(strings.Trim(route, "/"), "/")
	if len(segments) >= 2 && segments[0] == "v1" {
		return segments[1]
	}
	if segments[0] != "" && segments[0] != "v1" {
		return segments[0]
	}
	return "default"
}

// SchemaOf derives a JSON Schema from a Go type following encoding/json rules
// (json tag names, "-" and unexported fields dropped, embedded structs inlined).
func SchemaOf(t reflect.Type) *Schema { return schemaOfSeen(t, map[reflect.Type]bool{}) }

func schemaOfSeen(t reflect.Type, seen map[reflect.Type]bool) *Schema {
	nullable := false
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
		nullable = true
	}
	s := schemaOfType(t, seen)
	s.Nullable = nullable
	return s
}

func schemaOfType(t reflect.Type, seen map[reflect.Type]bool) *Schema {
	switch t.String() {
	case "time.Time":
		return &Schema{Type: "string", Format: "date-time"}
	case "json.RawMessage":
		return &Schema{}
	}
	switch t.Kind() {
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &Schema{Type: "integer"}
	case reflect.Float32, reflect.Float64:
		return &Schema{Type: "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return &Schema{Type: "string"}
		}
		return &Schema{Type: "array", Items: schemaOfSeen(t.Elem(), seen)}
	case reflect.Map:
		return &Schema{Type: "object"}
	case reflect.Interface:
		return &Schema{}
	case reflect.Struct:
		if seen[t] {
			return &Schema{Type: "object"}
		}
		seen[t] = true
		defer delete(seen, t)
		s := &Schema{Type: "object", Properties: map[string]*Schema{}}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, skip, inline := jsonFieldName(f)
			if skip || (f.PkgPath != "" && !f.Anonymous) {
				continue
			}
			if inline {
				ft := f.Type
				for ft.Kind() == reflect.Ptr {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					for k, v := range schemaOfSeen(ft, seen).Properties {
						s.Properties[k] = v
					}
				}
				continue
			}
			s.Properties[name] = schemaOfSeen(f.Type, seen)
		}
		return s
	}
	return &Schema{}
}

func jsonFieldName(f reflect.StructField) (name string, skip, inline bool) {
	tag := f.Tag.Get("json")
	first := tag
	if i := strings.IndexByte(tag, ','); i >= 0 {
		first = tag[:i]
	}
	if first == "-" {
		return "", true, false
	}
	if first == "" {
		if f.Anonymous {
			return "", false, true
		}
		return f.Name, false, false
	}
	return first, false, false
}

func describedOr(description, fallback string) string {
	if strings.TrimSpace(description) == "" {
		return fallback
	}
	return description
}
