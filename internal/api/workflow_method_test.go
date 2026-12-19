package api

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestMethodAnswerCarriesWorkflowAndTitles: the desk loads a controller
// method's document into the form, so it comes with the parts a GET gives:
// without _workflow the form fell back to the plain Submit button (#192).
func TestMethodAnswerCarriesWorkflowAndTitles(t *testing.T) {
	dir := workflowTestApp(t)
	for rel, src := range map[string]string{
		"doctypes/revista/revista.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({
  name: "Revista",
  idGeneration: { field: "sigla" },
  titleField: "nome",
  fields: [
    { fieldname: "sigla", fieldtype: "Data", label: "Sigla", reqd: true },
    { fieldname: "nome", fieldtype: "Data", label: "Nome" },
  ],
  permissions: [{ role: "All", read: true, write: true, create: true }],
});`,
		"doctypes/artigo/artigo.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({
  name: "Artigo",
  idGeneration: { series: "ART-.####" },
  submittable: true,
  fields: [
    { fieldname: "titulo", fieldtype: "Data", label: "Título", reqd: true },
    { fieldname: "conteudo", fieldtype: "Small Text", label: "Conteúdo" },
    { fieldname: "revista", fieldtype: "Link", options: "Revista", label: "Revista" },
    { fieldname: "workflow_state", fieldtype: "Data", label: "Workflow State" },
    { fieldname: "status", fieldtype: "Data", label: "Status" },
  ],
  permissions: [
    { role: "Autor", read: true, write: true, create: true },
    { role: "Editor", read: true, write: true, submit: true },
  ],
});`,
		"doctypes/artigo/artigo.controller.ts": `import { defineController } from "@ddcore/sdk";
export default defineController("Artigo", {
  methods: {
    publishIn(doc, args) {
      doc.revista = args.revista;
      doc.save();
      return 1;
    },
  },
});`,
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wf := setupWorkflowEnvIn(t, dir)
	x := wf.x

	x.expect(x.call("POST", "/api/resource/Revista", map[string]any{"sigla": "RB", "nome": "Revista Brasileira"}, wf.autor), 200, "")
	r := x.call("POST", "/api/resource/Artigo", map[string]any{"titulo": "A", "conteudo": "longo o bastante"}, wf.autor)
	x.expect(r, 200, "")
	path := "/api/resource/Artigo/" + fmt.Sprint(r.Body["data"].(map[string]any)["id"])

	r = x.call("POST", path+"/publishIn", map[string]any{"revista": "RB"}, wf.autor)
	x.expect(r, 200, "")
	data := r.Body["data"].(map[string]any)
	if fmt.Sprint(data["result"]) != "1" {
		t.Fatalf("result = %v", data["result"])
	}
	got := data["doc"].(map[string]any)

	r = x.call("GET", path, nil, wf.autor)
	x.expect(r, 200, "")
	want := r.Body["data"].(map[string]any)

	state, _ := want["_workflow"].(map[string]any)
	if acts, _ := state["actions"].([]any); len(acts) != 1 {
		t.Fatalf("the GET should offer one action, got %v", want["_workflow"])
	}
	titles, _ := want["_linkTitles"].(map[string]any)
	if titles["Revista"] == nil {
		t.Fatalf("the GET should resolve the link's title, got %v", want["_linkTitles"])
	}
	for _, k := range []string{"_workflow", "_linkTitles"} {
		if !reflect.DeepEqual(got[k], want[k]) {
			t.Errorf("%s of the method's answer = %v, a GET gives %v", k, got[k], want[k])
		}
	}
}
