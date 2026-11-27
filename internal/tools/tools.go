// Package tools defines garmin-mcp's MCP tools and prompts.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/garmin"
)

// Obj is a JSON object.
type Obj = map[string]any

// Context is shared by the tool definitions.
type Context struct {
	Server *mcp.Server
	Client *garmin.Client
	config.Tools
	// Registered records each registered tool's toolset, for the docs generator.
	Registered map[string]Info
	// available holds every tool registered under these settings, found by a first pass
	// over the definitions (probe), so descriptions can mention only tools that exist.
	available map[string]bool
	probe     bool
}

// ifTool returns text when the named tool is registered under the current settings and ""
// otherwise. Descriptions use it to point at a tool in another toolset, so a model is
// never sent to a tool it can't call.
func (c *Context) ifTool(name, text string) string {
	if c.available[name] {
		return text
	}
	return ""
}

// Info describes a registered tool.
type Info struct {
	Toolset string
	// SavesFiles is true for a tool that writes to GARMIN_FILES_DIR.
	SavesFiles bool
}

// Def describes a tool.
type Def struct {
	Toolset     string
	Name        string
	Title       string
	Description string
	// SavesFiles marks a tool that writes a file on the server's machine. It is only
	// registered when GARMIN_FILES_DIR is set, and isn't marked read-only.
	SavesFiles bool
	// Enums restricts string arguments to fixed values, keyed by argument name.
	Enums map[string][]string
	// Empty replaces the general note on a result with no data, for a tool where "nothing
	// here" has a more likely reason than a device that doesn't record it.
	Empty string
	// Smaller replaces "Ask for fewer days" in the message refusing a result that is too
	// large, for a tool whose size isn't set by a range of days.
	Smaller string
}

func boolPtr(b bool) *bool { return &b }

// schemaFor infers the input schema from In: descriptions come from `jsonschema` tags,
// optional fields have `omitempty`, and Enums become enum lists.
func schemaFor[In any](d Def) *jsonschema.Schema {
	s, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("tool %s: %v", d.Name, err))
	}
	var walk func(*jsonschema.Schema)
	walk = func(s *jsonschema.Schema) {
		if s == nil {
			return
		}
		// Optional pointer and slice fields infer as ["null", T]; plain T reads better, and
		// omitting the argument is how to leave it out.
		if len(s.Types) == 2 && contains(s.Types, "null") {
			for _, t := range s.Types {
				if t != "null" {
					s.Type, s.Types = t, nil
				}
			}
		}
		for name, p := range s.Properties {
			if values, ok := d.Enums[name]; ok {
				p.Enum = nil
				for _, v := range values {
					p.Enum = append(p.Enum, v)
				}
			}
			walk(p)
			walk(p.Items)
		}
	}
	walk(s)
	return s
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// textResult renders a handler's value as JSON. It isn't indented: Garmin's data is
// mostly numbers in nested lists, and indenting them nearly doubles the size.
func textResult(v any, maxChars int, smaller string) *mcp.CallToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(fmt.Sprintf("%v", v))
	}
	if maxChars > 0 && len(b) > maxChars {
		return errorResult(tooLarge(v, len(b), maxChars, smaller))
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Error: " + msg}}, IsError: true}
}

// tooLarge explains how to ask for less when a result is over the limit, naming the
// fields there are to choose from.
func tooLarge(v any, size, maxChars int, smaller string) string {
	msg := fmt.Sprintf("the result is %d characters, over this server's limit of %d (GARMIN_MAX_RESULT_CHARS). ", size, maxChars)
	if smaller != "" {
		return msg + smaller + "."
	}
	msg += "Ask for fewer days"
	out, _ := v.(Obj)
	item := out["data"]
	if item == nil {
		item = out["items"]
	}
	if list, ok := item.([]any); ok && len(list) > 0 {
		item = list[0]
	}
	if obj, ok := item.(Obj); ok && len(obj) > 0 {
		names := make([]string, 0, len(obj))
		for k := range obj {
			names = append(names, k)
		}
		sort.Strings(names)
		msg += ", or pass fields to keep only some of: " + strings.Join(names, ", ")
	}
	if _, thinned := out["thinned"]; !thinned && out["data"] != nil {
		msg += " (and leave out raw: true if you set it)"
	}
	return msg + "."
}

// add registers a tool if its toolset is enabled.
func add[In any](c *Context, d Def, h func(ctx context.Context, in In) (any, error)) {
	if !c.Toolsets[d.Toolset] || (d.SavesFiles && c.FilesDir == "") {
		return
	}
	if c.probe {
		c.available[d.Name] = true
		return
	}
	// Every tool only reads from Garmin. Open world is false: nothing reaches beyond the
	// user's own Garmin account.
	ann := &mcp.ToolAnnotations{Title: d.Title, ReadOnlyHint: !d.SavesFiles, IdempotentHint: !d.SavesFiles, OpenWorldHint: boolPtr(false)}
	if d.SavesFiles {
		ann.DestructiveHint = boolPtr(false) // files are never overwritten
	}
	tool := &mcp.Tool{Name: d.Name, Title: d.Title, Description: d.Description, Annotations: ann, InputSchema: schemaFor[In](d)}
	mcp.AddTool(c.Server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		out, err := h(ctx, in)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if obj, ok := out.(Obj); ok && d.Empty != "" && obj["note"] == noData {
			obj["note"] = d.Empty
		}
		return textResult(out, c.MaxResultChars, d.Smaller), nil, nil
	})
	if c.Registered != nil {
		c.Registered[d.Name] = Info{Toolset: d.Toolset, SavesFiles: d.SavesFiles}
	}
}

// NoArgs is the input of tools without arguments.
type NoArgs struct{}
