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
	fmt.Fprintln(os.Stderr, "  obctl notices")
	fmt.Fprintln(os.Stderr, "  obctl audio")
	fmt.Fprintln(os.Stderr, "  obctl display")
	fmt.Fprintln(os.Stderr, "  obctl display-state")
	fmt.Fprintln(os.Stderr, "  obctl display-restore  (turn the internal panel back on)")
	fmt.Fprintln(os.Stderr, "  obctl display-position OUTPUT off|left|right|above|mirror  (on for the internal panel)")
	fmt.Fprintln(os.Stderr, "  obctl display-resolution OUTPUT WxH [RATE]")
	fmt.Fprintln(os.Stderr, "  obctl hud")
	fmt.Fprintln(os.Stderr, "  obctl volume up|down|mute  (aliases: volup, voldown, mute)")
	fmt.Fprintln(os.Stderr, "  obctl device INDEX|next|prev (aliases: devnext, devprev)")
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
	case "notices":
		req = ipc.Request{Cmd: "notices"}
	case "audio", "menu":
		req = ipc.Request{Cmd: "menu", Args: []string{"audio"}}
	case "display":
		req = ipc.Request{Cmd: "menu", Args: []string{"display"}}
	case "display-state":
		req = ipc.Request{Cmd: "display-state"}
	case "display-restore":
		req = ipc.Request{Cmd: "display-restore"}
	case "display-position":
		if len(os.Args) != 4 {
			usage()
		}
		req = ipc.Request{Cmd: "display-position", Args: os.Args[2:4]}
	case "display-resolution":
		if len(os.Args) != 4 && len(os.Args) != 5 {
			usage()
		}
		req = ipc.Request{Cmd: "display-resolution", Args: os.Args[2:]}
	case "hud":
		req = ipc.Request{Cmd: "hud"}
	case "volume":
		if len(os.Args) != 3 {
			usage()
		}
		req = ipc.Request{Cmd: "volume", Args: os.Args[2:3]}
	case "volup":
		req = ipc.Request{Cmd: "volume", Args: []string{"up"}}
	case "voldown":
		req = ipc.Request{Cmd: "volume", Args: []string{"down"}}
	case "mute":
		req = ipc.Request{Cmd: "volume", Args: []string{"mute"}}
	case "device":
		if len(os.Args) != 3 {
			usage()
		}
		req = ipc.Request{Cmd: "device", Args: os.Args[2:3]}
	case "devnext":
		req = ipc.Request{Cmd: "device", Args: []string{"next"}}
	case "devprev":
		req = ipc.Request{Cmd: "device", Args: []string{"prev"}}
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
