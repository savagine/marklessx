//go:build js && wasm

// Command wasm exposes the engine to JavaScript as globalThis.marklessx.
package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/savagine/marklessx"
)

func main() {
	api := map[string]any{
		"version": marklessx.Version,
		"formats": js.FuncOf(func(js.Value, []js.Value) any { return encode(marklessx.Formats()) }),
		"rules":   js.FuncOf(func(js.Value, []js.Value) any { return encode(marklessx.Rules()) }),
		"inspect": js.FuncOf(func(_ js.Value, a []js.Value) any {
			data, name, opt, err := args(a)
			if err != nil {
				return fail(err)
			}
			rep, err := marklessx.Inspect(data, name, opt)
			if err != nil {
				return fail(err)
			}
			return map[string]any{"report": encode(rep)}
		}),
		"clean": js.FuncOf(func(_ js.Value, a []js.Value) any {
			data, name, opt, err := args(a)
			if err != nil {
				return fail(err)
			}
			out, rep, err := marklessx.Clean(data, name, opt)
			if err != nil {
				return fail(err)
			}
			buf := js.Global().Get("Uint8Array").New(len(out))
			js.CopyBytesToJS(buf, out)
			return map[string]any{"report": encode(rep), "data": buf}
		}),
	}
	js.Global().Set("marklessx", js.ValueOf(api))
	if ready := js.Global().Get("marklessxReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {}
}

// args reads (Uint8Array, name, optionsJSON).
func args(a []js.Value) (data []byte, name string, opt marklessx.Options, err error) {
	if len(a) > 2 && a[2].Type() == js.TypeString {
		if err = json.Unmarshal([]byte(a[2].String()), &opt); err != nil {
			return
		}
	}
	if len(a) > 1 && a[1].Type() == js.TypeString {
		name = a[1].String()
	}
	if len(a) > 0 && a[0].InstanceOf(js.Global().Get("Uint8Array")) {
		data = make([]byte, a[0].Length())
		js.CopyBytesToGo(data, a[0])
	}
	return
}

func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

func fail(err error) any { return map[string]any{"error": err.Error()} }
