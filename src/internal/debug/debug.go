package debug

import (
	"fmt"
	"os"
)

func Enabled() bool {
	v := os.Getenv("MERHAB_MAIL_DEBUG")
	return v != "" && v != "0" && v != "false"
}

func Log(where, format string, args ...any) {
	if !Enabled() {
		return
	}
	fmt.Fprintf(os.Stderr, "[mail-debug] %s: %s\n", where, fmt.Sprintf(format, args...))
}
