// doc.go carries the package godoc for creelconfig.

// Package creelconfig owns the hub-wide creel.yaml.
// It names which other hubs' orch this hub obeys, and how many bytes the hub's tented senders may post to Slack a day.
//
// creel.trusted_hubs lists the trusted hubs by repository name, owner/repo.
// Each name is read from the hub's origin remote.
// The key is classified guard, since it grants authority over this hub's agents.
// A worktree's local override therefore cannot set it.
//
// creel.tented_slack_daily_bytes bounds the body bytes the hub's tented senders post to Slack in one UTC day.
// It counts their posts through the relay and to another machine.
// It is classified confinement, so only the hub's default layer sets it.
// KeyName renders a key in full for the messages that name it.
//
// LoadConfig degrades to the template when the hub holds no creel.yaml, so a hub with no file trusts no hub.
// The module sits apart from the creel engine because configreg registers its template,
// and the engine would otherwise import configreg's dependencies.
// LoadConfig never resolves cwd itself: the caller hands it the directories.
package creelconfig
