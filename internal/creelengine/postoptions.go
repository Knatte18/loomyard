// postoptions.go declares what a caller chooses of a post and what the post answers.

package creelengine

// PostOptions are the choices of a post beyond its receiver and body.
type PostOptions struct {
	// Wait registers a wait for the reply to the new message, before any reply can arrive; it implies ExpectReply.
	Wait bool
	// AwaitDelivery registers a wait for the receiving hub's answer to a post to another hub.
	// Every other post, and one with Wait, ignores it.
	AwaitDelivery bool
	// Interrupt stops the receiver's running turn first.
	Interrupt bool
	// ExpectReply marks the message as expecting a reply from its holder.
	ExpectReply bool
	// Tags are the topic and run the message carries.
	Tags PostTags
}

// PostResult is what a post did and what it learned of its receiver.
type PostResult struct {
	// ID is the new message's id.
	ID int64
	// Interrupted reports whether the post stopped the receiver's running turn.
	Interrupted bool
	// Waiter is the wait the options registered, for the reply or for the delivery, nil without one.
	Waiter *Waiter
	// ReceiverLive reports whether the receiver had a live pane when the post or reply was stored.
	// For one to this hub's Slack relay program whose state could be checked, it reports whether the relay runs.
	// It is nil when creel cannot tell: for any other post to a program and for a strand of another hub or machine.
	ReceiverLive *bool
	// Warning names a receiver that is not live and the command that starts it, and is empty for every other post or reply.
	Warning string
	// Delivered reports whether the Slack relay was running to take the mail, at the time it was stored.
	// False means the mail waits for the relay to start.
	// It is nil for every post or reply but one to this hub's relay program.
	Delivered *bool
}
