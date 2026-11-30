package cli

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"dm/internal/transport"
	"dm/internal/wire"
)

// runSize prints the session's size, or sets it from COLSxROWS. The server
// refuses a set while a sizing client owns the size, so the refusal reaches
// the operator as the server wrote it.
func runSize(c *cmdFlags) error {
	m := wire.Msg{Action: "size"}
	if len(c.args) > 0 {
		cols, rows, err := parseSize(c.args[0])
		if err != nil {
			return err
		}
		m.Cols, m.Rows = cols, rows
	}
	reply, err := transport.RPC(c.session, m)
	if err != nil {
		return err
	}
	if !reply.OK {
		return fmt.Errorf("%s", reply.Error)
	}
	var res struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	if err := json.Unmarshal(reply.Res, &res); err != nil {
		return fmt.Errorf("size: %w", err)
	}
	fmt.Printf("%dx%d\n", res.Cols, res.Rows)
	return nil
}

// parseSize reads the COLSxROWS form dm size prints, so the command that reads
// a size can also set it.
func parseSize(s string) (int, int, error) {
	bad := fmt.Errorf("size: want COLSxROWS, such as 133x43")
	colsText, rowsText, ok := strings.Cut(s, "x")
	if !ok {
		return 0, 0, bad
	}
	cols, err := strconv.Atoi(colsText)
	if err != nil {
		return 0, 0, bad
	}
	rows, err := strconv.Atoi(rowsText)
	if err != nil {
		return 0, 0, bad
	}
	if cols < 1 || rows < 1 {
		return 0, 0, bad
	}
	return cols, rows, nil
}
