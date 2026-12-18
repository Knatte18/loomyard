<!-- This is how a session that ran one lens reviewer per lens keeps their reports:
     it writes nothing while any of them is outstanding, and saves each report before it judges.
     The twill directive, burler's fix self-check and burler's fanned cluster rules include it with no pipeline, after their own spawn and wait steps.
     Its marker {{.fan_member}} is the word for one reviewer, such as a fork or a subagent.
     That marker, {{.lens_report_path}} and {{.lens_report_spec_path}} are filled from the includer's values.
     It declares no engine block. -->

Write and edit nothing while any {{.fan_member}} is outstanding, whatever an early report says: judge only once the last {{.fan_member}} has returned, with every finding in view.
Once the last {{.fan_member}} has returned, and before you judge, save each {{.fan_member}}'s final message verbatim to `{{.lens_report_path}}`, with its lens name for `<lens>`, in the format `{{.lens_report_spec_path}}` defines; a {{.fan_member}} that returned no report gets its file too.
