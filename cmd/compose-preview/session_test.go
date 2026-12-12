package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/renderer"
)

type protocolRenderer struct{ calls int }

func (r *protocolRenderer) Render(context.Context, []string) (renderer.Output, error) {
	r.calls++
	if r.calls == 1 {
		return renderer.Output{}, errors.New("compile error")
	}
	return renderer.Output{Images: []renderer.Image{{MethodFQN: "example.Preview", PreviewID: "Preview", Case: "0.png", PNG: []byte("new pixels")}}, Fingerprint: "fresh"}, nil
}
func TestStdioSessionRecoversAndDoesNotEmitStalePaths(t *testing.T) {
	dir := t.TempDir()
	input := fmt.Sprintf("{\"id\":0,\"fqns\":[]}\n{\"id\":1,\"fqns\":[\"example.Preview\"],\"output\":%q}\n{\"id\":2,\"fqns\":[\"example.Preview\"],\"output\":%q}\n{\"id\":3,\"op\":\"close\"}\n", dir, dir)
	var output bytes.Buffer
	engine := &protocolRenderer{}
	if err := serveSession(context.Background(), engine, bytes.NewBufferString(input), &output); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&output)
	var rows []sessionResponse
	for decoder.More() {
		var row sessionResponse
		if err := decoder.Decode(&row); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	if len(rows) != 4 || rows[0].Success || rows[1].Success || len(rows[1].Images) != 0 {
		t.Fatalf("invalid failure responses: %+v", rows)
	}
	if !rows[2].Success || len(rows[2].Images) != 1 || rows[2].Fingerprint != "fresh" {
		t.Fatalf("no successful recovery: %+v", rows[2])
	}
	data, err := os.ReadFile(rows[2].Images[0].Path)
	if err != nil || string(data) != "new pixels" {
		t.Fatal("returned wrong output file")
	}
	if engine.calls != 2 || !rows[3].Success {
		t.Fatal("invalid requests/close executed a render")
	}
}
func TestSaveMultipleMethodsWithSamePreviewName(t *testing.T) {
	result := renderer.Output{Images: []renderer.Image{{MethodFQN: "one.HomeKt.Preview", PreviewID: "Preview", Case: "0.png", PNG: []byte("one")}, {MethodFQN: "two.HomeKt.Preview", PreviewID: "Preview", Case: "0.png", PNG: []byte("two")}}}
	paths, err := saveImages(result, filepath.Join(t.TempDir(), "previews"))
	if err != nil || len(paths) != 2 || paths[0] == paths[1] {
		t.Fatalf("method outputs collided: %v %v", paths, err)
	}
}
