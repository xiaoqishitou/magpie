package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/edit"
)

// copilotVSUser is ConfiguredBringYourOwnModel_v2.json as Visual Studio
// 18.11 writes one with a provider of the user's, nothing else taken.
const copilotVSUser = `[
  {
    "SchemaVersion": 5,
    "Name": "ollama",
    "ReferenceId": "11111111111111111111111111111111",
    "UserConfigurationId": "",
    "IsApiKeyAvailable": false,
    "Models": [
      {
        "Id": "qwen3-coder:30b",
        "DisplayName": "qwen3-coder:30b",
        "IsToolCallingEnabled": true,
        "IsVisionEnabled": false,
        "MaxInputTokens": 131072,
        "MaxOutputTokens": 8192,
        "ProviderName": "ollama",
        "IsCustom": false,
        "IsSelected": true,
        "CustomURL": "",
        "WireApi": "Completions"
      }
    ],
    "Endpoint": 10,
    "IsEnabled": true,
    "CustomURL": ""
  }
]
`

// Visual Studio 2026 takes magpie as a custom endpoint provider in its own
// Bring Your Own Model file, written as its Manage Models dialog writes
// one, beside the user's providers, which stay; a model unticked in Manage
// Models stays unticked through a sync; off leaves the user's provider.
func TestCopilotVisualStudio(t *testing.T) {
	home := syncHome(t)
	path := vsTestPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(copilotVSUser), 0o600); err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(All(), func(x *Agent) bool { return x.ID == copilotVSID }) {
		t.Fatal("Copilot (Visual Studio) is not among the agents")
	}
	a := copilotVisualStudioAt(path, func() bool { return false })
	f := a.Field("provider")
	if f == nil || f.Get() != "" || a.Wired() || a.Detected() {
		t.Fatalf("before: %v %v %v", f, a.Wired(), a.Detected())
	}
	if err := a.Apply("provider", magpieID); err != nil {
		t.Fatal(err)
	}
	if f.Get() != magpieID || !a.Wired() || !a.Detected() {
		t.Fatalf("after: %q %v %v", f.Get(), a.Wired(), a.Detected())
	}
	if d := a.Check(); d != "" {
		t.Fatalf("check: %s", d)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}

	file := readFile(path)
	var items []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(file), &items); err != nil {
		t.Fatalf("%v\n%s", err, file)
	}
	if len(items) != 2 {
		t.Fatalf("%d providers: %s", len(items), file)
	}
	var user, ours map[string]json.RawMessage
	for _, it := range items {
		var name string
		json.Unmarshal(it["Name"], &name)
		switch name {
		case "ollama":
			user = it
		case copilotVSProvider:
			ours = it
		}
	}
	if user == nil || ours == nil {
		t.Fatalf("providers: %s", file)
	}
	var want []map[string]json.RawMessage
	json.Unmarshal([]byte(copilotVSUser), &want)
	for k, v := range want[0] {
		if !sameJSON(string(user[k]), v) {
			t.Errorf("the user's %s changed: %s", k, user[k])
		}
	}

	if got := gjson.Get(string(ours["Endpoint"]), "@this").Int(); got != copilotVSEndpoint {
		t.Errorf("endpoint %d", got)
	}
	models := gjson.Get(string(ours["Models"]), "@this").Array()
	if len(models) == 0 {
		t.Fatalf("no models: %s", ours["Models"])
	}
	var found bool
	for _, m := range models {
		if m.Get("Id").String() != "relay/glm-4.6" {
			continue
		}
		found = true
		if m.Get("ProviderName").String() != copilotVSProvider ||
			m.Get("CustomURL").String() != copilotVSBase() ||
			m.Get("WireApi").String() != "Completions" ||
			!m.Get("IsCustom").Bool() || !m.Get("IsToolCallingEnabled").Bool() ||
			!m.Get("IsSelected").Bool() ||
			m.Get("MaxInputTokens").Int() != 204800 ||
			m.Get("MaxOutputTokens").Int() <= 0 {
			t.Errorf("model: %s", m.Raw)
		}
	}
	if !found {
		t.Errorf("relay/glm-4.6 not listed: %s", ours["Models"])
	}

	// unticked in Manage Models, it stays unticked through a sync
	for i := range items {
		var name string
		json.Unmarshal(items[i]["Name"], &name)
		if name != copilotVSProvider {
			continue
		}
		var ms []map[string]any
		json.Unmarshal(items[i]["Models"], &ms)
		for _, m := range ms {
			if m["Id"] == "relay/glm-4.6" {
				m["IsSelected"] = false
			}
		}
		items[i]["Models"], _ = json.Marshal(ms)
	}
	b, _ := json.Marshal(items)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	raw, _ := edit.GetJSONItem(path, copilotVSWhere)
	for _, m := range gjson.Parse(raw).Get("Models").Array() {
		if m.Get("Id").String() == "relay/glm-4.6" && m.Get("IsSelected").Bool() {
			t.Error("a model unticked in Manage Models was shown again")
		}
	}

	// a model's endpoint changed elsewhere: told
	var changed []map[string]json.RawMessage
	json.Unmarshal([]byte(readFile(path)), &changed)
	for _, it := range changed {
		var name string
		json.Unmarshal(it["Name"], &name)
		if name != copilotVSProvider {
			continue
		}
		var ms []map[string]any
		json.Unmarshal(it["Models"], &ms)
		ms[0]["CustomURL"] = "http://127.0.0.1:9/v1/chat/completions"
		it["Models"], _ = json.Marshal(ms)
	}
	b, _ = json.Marshal(changed)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if d := a.Check(); d == "" {
		t.Error("a changed endpoint isn't told")
	}

	if err := a.Apply("provider", ""); err != nil {
		t.Fatal(err)
	}
	if f.Get() != "" || a.Wired() {
		t.Fatalf("after off: %s", readFile(path))
	}
	var left []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(readFile(path)), &left); err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 {
		t.Fatalf("after off: %s", readFile(path))
	}
	for k, v := range want[0] {
		if !sameJSON(string(left[0][k]), v) {
			t.Errorf("the user's %s changed: %s", k, left[0][k])
		}
	}
	// off, a sync leaves it off
	if err := a.Sync(); err != nil || a.Wired() {
		t.Fatalf("sync after off: %v %s", err, readFile(path))
	}
}

// A provider the user already had under Visual Studio's one custom endpoint
// name is magpie's while it is connected, stashed whole, and put back byte
// for byte when magpie leaves.
func TestCopilotVisualStudioKeepsTheUsersCustomEndpoint(t *testing.T) {
	home := syncHome(t)
	path := vsTestPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	user := `[{"SchemaVersion":5,"Name":"openai-compatible","ReferenceId":"22222222222222222222222222222222","UserConfigurationId":"","IsApiKeyAvailable":false,"Models":[{"Id":"my-model","DisplayName":"My Model","IsToolCallingEnabled":true,"IsVisionEnabled":false,"MaxInputTokens":8000,"MaxOutputTokens":1000,"ProviderName":"openai-compatible","IsCustom":true,"IsSelected":true,"CustomURL":"http://127.0.0.1:8944/v1/chat/completions","WireApi":"Completions"}],"Endpoint":11,"IsEnabled":true,"CustomURL":"http://127.0.0.1:8944/v1"}]`
	if err := os.WriteFile(path, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	a := copilotVisualStudioAt(path, func() bool { return false })
	if a.Wired() {
		t.Fatal("the user's own provider reads as magpie's")
	}
	if err := a.Apply("provider", magpieID); err != nil {
		t.Fatalf("%v\nfile: %s", err, readFile(path))
	}
	if !a.Wired() || a.Check() != "" {
		t.Fatalf("connect: %v %s", a.Wired(), a.Check())
	}
	if err := a.Apply("provider", ""); err != nil {
		t.Fatal(err)
	}
	if a.Wired() {
		t.Fatalf("after off: %s", readFile(path))
	}
	if got := readFile(path); !sameJSONText(t, got, user) {
		t.Errorf("the user's provider came back as:\n%s\nwant:\n%s", got, user)
	}
}

// Visual Studio installed but never given a custom model has no file:
// connecting makes one, and Disconnect takes it away again when nothing
// else was in it.
func TestCopilotVisualStudioMakesAndTakesTheFile(t *testing.T) {
	home := syncHome(t)
	path := vsTestPath(home)
	a := copilotVisualStudioAt(path, func() bool { return true })
	if !a.Detected() {
		t.Fatal("an installed Visual Studio isn't detected")
	}
	if err := a.Apply("provider", magpieID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("no file: %v", err)
	}
	if st, _ := os.Stat(filepath.Dir(path)); runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		t.Errorf("folder mode %v", st.Mode().Perm())
	}
	if err := a.Apply("provider", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the file magpie made is still there: %v", err)
	}
}

// vsTestPath is the file copilotVSPath names with home at a test's own
// folder: the tests pass it straight to the agent, so a machine's real
// %LOCALAPPDATA% is never read or written.
func vsTestPath(home string) string {
	return filepath.Join(home, "AppData", "Local", "Microsoft", "VisualStudio", "Copilot", "BringYourOwnModel", "ConfiguredBringYourOwnModel_v2.json")
}
