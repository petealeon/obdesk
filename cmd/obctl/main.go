// obctl is a thin client for obdeskd.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"obdesk/internal/ipc"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage:")
	fmt.Fprintln(os.Stderr, "  obctl ping")
	fmt.Fprintln(os.Stderr, "  obctl state")
	fmt.Fprintln(os.Stderr, "  obctl audio")
	fmt.Fprintln(os.Stderr, "  obctl hud")
	fmt.Fprintln(os.Stderr, "  obctl set CONTROL VALUE")
	os.Exit(2)
}

func call(req ipc.Request) ipc.Response {
	resp, err := ipc.Call(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "obctl:", err)
		os.Exit(1)
	}
	if !resp.OK {
		fmt.Fprintln(os.Stderr, "obctl:", resp.Error)
		os.Exit(1)
	}
	return resp
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}

	var req ipc.Request
	switch os.Args[1] {
	case "ping":
		req = ipc.Request{Cmd: "ping"}
	case "state":
		req = ipc.Request{Cmd: "state"}
	case "audio", "menu":
		req = ipc.Request{Cmd: "menu"}
	case "hud":
		req = ipc.Request{Cmd: "hud"}
	case "set":
		if len(os.Args) != 4 {
			usage()
		}
		req = ipc.Request{Cmd: "set", Args: os.Args[2:4]}
	default:
		usage()
	}

	resp := call(req)

	if len(resp.Data) > 0 {
		var pretty interface{}
		if err := json.Unmarshal(resp.Data, &pretty); err == nil {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(pretty)
			return
		}
		fmt.Println(string(resp.Data))
		return
	}
	if resp.Action != "" {
		fmt.Println(resp.Action)
	}
}
