package cli

import (
	"io"
	"strings"

	"github.com/spf13/cobra"

	uicopy "github.com/openvaultdb/ovdb/copy"
	"github.com/openvaultdb/ovdb/internal/jsoncompat"
	"github.com/openvaultdb/ovdb/internal/setup"
)

// Status implements `ovdb status`: a pure read that never starts a
// server (first-run-onboarding#REQ:status-command).
func (a *App) Status(cmd *cobra.Command, jsonOut bool) error {
	return run(func(cmd *cobra.Command, _ []string) error {
		t, err := a.resolve(0)
		if err != nil {
			return err
		}
		body, err := a.local(cmd, t).Status(cmd.Context())
		if err != nil {
			return err
		}
		var status setup.Status
		if err := jsoncompat.Unmarshal(body, &status); err != nil {
			return err
		}
		printer{cmd: cmd, json: jsonOut}.document(body, func(w io.Writer) {
			say(w, uicopy.T("status.title", map[string]string{"version": status.Version}))
			say(w, "")
			if len(status.Databases) > 0 {
				// The returning-user summary Home shows too
				// (first-run-onboarding#REQ:returning-user-home).
				parts := []string{}
				for _, ref := range setup.StatusLine(status.Server, status.Databases, status.Context) {
					parts = append(parts, uicopy.T(ref.Key, ref.Params))
				}
				say(w, strings.Join(parts, " · "))
				say(w, "")
			}
			writeServer(w, status.Server)
			say(w, "")
			say(w, uicopy.T("status.home", map[string]string{"dir": status.Locations.Home}))
			say(w, uicopy.T("status.runtime", map[string]string{"dir": status.Locations.Runtime}))
			say(w, uicopy.T("status.data", map[string]string{"dir": status.Locations.Data}))
			say(w, "")
			if len(status.Databases) == 0 {
				say(w, uicopy.T("home.status.databases_none", nil))
			} else {
				say(w, uicopy.T("databases.title", nil)+":")
				for _, db := range status.Databases {
					line := "  " + db.ID + " · " + EngineName(db.Engine) + " · " + StateLabel(db.State)
					if db.Reason != "" {
						line += " · " + db.Reason
					}
					say(w, line)
				}
			}
			say(w, "")
			say(w, uicopy.T("status.telemetry", map[string]string{"state": telemetryStateLabel(status.Telemetry.State)}))
			if status.Telemetry.ReasonText != "" {
				say(w, "  "+status.Telemetry.ReasonText)
			}
			say(w, "")
			say(w, uicopy.T("problem.what_you_can_do", nil))
			writeNext(w, status.Next)
		})
		return nil
	})(cmd, nil)
}
