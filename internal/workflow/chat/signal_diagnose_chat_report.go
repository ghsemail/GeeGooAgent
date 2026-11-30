package chat

import (
	"fmt"
	"strings"
)

func appendSignalDiagnoseChatBody(b *strings.Builder, flow *Flow) {
	if flow == nil {
		return
	}
	if flow.SignalEval.Method != "" {
		appendSignalEvalSectionForFlow(b, flow)
	}
	if v := strings.TrimSpace(flow.DiagnoseVerdict); v != "" {
		fmt.Fprintf(b, "\n\n**diagnose 结论**：%s", v)
		if s := strings.TrimSpace(flow.DiagnoseSummary); s != "" {
			fmt.Fprintf(b, " — %s", s)
		}
	}
}
