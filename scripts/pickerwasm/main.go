//go:build js && wasm

// WASM entry: exposes globalThis.inquireBook with registerFont and
// render. render is synchronous (blocks the tab while rendering —
// a real integration wants a Worker); it returns
// {bytes: Uint8Array, pages: number} or {error: string}.
package main

import (
	"syscall/js"

	"github.com/lapingvino/devotional-pwa/scripts/bookgen"
)

func main() {
	js.Global().Set("inquireBook", js.ValueOf(map[string]any{
		"registerFont": js.FuncOf(func(_ js.Value, args []js.Value) any {
			family, style := args[0].String(), args[1].String()
			data := make([]byte, args[2].Length())
			js.CopyBytesToGo(data, args[2])
			bookgen.RegisterFont(family, style, data)
			return len(data)
		}),
		"registerScriptFont": js.FuncOf(func(_ js.Value, args []js.Value) any {
			data := make([]byte, args[1].Length())
			js.CopyBytesToGo(data, args[1])
			bookgen.RegisterScriptFont(args[0].String(), data)
			return len(data)
		}),
		"render": js.FuncOf(func(_ js.Value, args []js.Value) any {
			dj, format := args[0].String(), args[1].String()
			title, subtitle, lang, id := args[2].String(), args[3].String(), args[4].String(), args[5].String()
			res, err := bookgen.Render(dj, format, title, subtitle, lang, id)
			if err != nil {
				return map[string]any{"error": err.Error()}
			}
			out := js.Global().Get("Uint8Array").New(len(res.Bytes))
			js.CopyBytesToJS(out, res.Bytes)
			return map[string]any{"bytes": out, "pages": res.Pages}
		}),
	}))
	select {} // keep the runtime alive for JS calls
}
