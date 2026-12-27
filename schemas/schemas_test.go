package schemas

import (
	"bytes"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

func TestSchemasCompile(t *testing.T) {
	for _, name := range []string{"product.schema.json", "release.schema.json", "update-feed.schema.json", "prepared-release.schema.json", "update-event.schema.json", "update-result.schema.json"} {
		data, err := FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		compiler := jsonschema.NewCompiler()
		url := "mem://" + name
		if err := compiler.AddResource(url, bytes.NewReader(data)); err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		if _, err := compiler.Compile(url); err != nil {
			t.Fatalf("compile %s: %v", name, err)
		}
	}
}
