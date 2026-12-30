package message

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const schemaFile = "schemas/email-1.json"

// closed is the schema with every unknown field refused, so that it can't miss one that Detail has.
var closed = sync.OnceValues(func() (*jsonschema.Schema, error) {
	data, err := os.ReadFile(schemaFile)
	if err != nil {
		return nil, err
	}
	tree, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var closeAll func(node any)
	closeAll = func(node any) {
		switch node := node.(type) {
		case map[string]any:
			if node["type"] == "object" {
				node["additionalProperties"] = false
			}
			for _, child := range node {
				closeAll(child)
			}
		case []any:
			for _, child := range node {
				closeAll(child)
			}
		}
	}
	closeAll(tree)
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(schemaFile, tree); err != nil {
		return nil, err
	}
	return c.Compile(schemaFile)
})

func checkDetail(t testing.TB, detail []byte) {
	t.Helper()
	schema, err := closed()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(detail))
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(doc); err != nil {
		t.Errorf("detail isn't as its schema says: %v", err)
	}
}

// The schema and the Go types have the same fields, and the same ones are always there.
func TestSchemaMatchesDetail(t *testing.T) {
	data, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	type object struct {
		Required   []string          `json:"required"`
		Properties map[string]object `json:"properties"`
		Items      *object           `json:"items"`
	}
	var schema struct {
		object `json:",inline"`
		Defs   map[string]object `json:"$defs"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string]struct {
		in object
		of reflect.Type
	}{
		"detail":      {schema.object, reflect.TypeFor[Detail]()},
		"unsubscribe": {schema.Properties["unsubscribe"], reflect.TypeFor[Unsubscribe]()},
		"verdicts":    {schema.Properties["verdicts"], reflect.TypeFor[Verdicts]()},
		"address":     {*schema.Defs["addresses"].Items, reflect.TypeFor[Address]()},
	} {
		var fields, required []string
		for field := range pair.of.Fields() {
			tag, optional := strings.CutSuffix(field.Tag.Get("json"), ",omitempty")
			fields = append(fields, tag)
			if !optional {
				required = append(required, tag)
			}
		}
		var inSchema []string
		for field := range pair.in.Properties {
			inSchema = append(inSchema, field)
		}
		for _, list := range [][]string{fields, required, inSchema, pair.in.Required} {
			slices.Sort(list)
		}
		if !slices.Equal(fields, inSchema) || !slices.Equal(required, pair.in.Required) {
			t.Errorf("%s: Go has %q with %q required, the schema %q with %q", name, fields, required, inSchema, pair.in.Required)
		}
	}
}
