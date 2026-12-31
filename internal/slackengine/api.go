// api.go implements the Slack Web API client and the types of its answers and errors.

package slackengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the base URL of Slack's Web API, which ends in a slash.
// A method name is appended to it.
const DefaultBaseURL = "https://slack.com/api/"

const (
	// requestTimeout bounds one request to Slack.
	requestTimeout = 20 * time.Second
	// historyPageLimit is how many messages one conversations.history request asks for.
	historyPageLimit = 200
	// defaultRetryAfter is the wait a rate-limited answer with no usable Retry-After header reads as.
	defaultRetryAfter = time.Second
	// rateLimitedCode is the error code Slack answers a rate-limited call with.
	rateLimitedCode = "ratelimited"
	// messageRateLimitedCode is the error code Slack answers a post with when the app has posted too many messages.
	messageRateLimitedCode = "rate_limited"
	// postMessageMethod is the Web API method that posts a message.
	postMessageMethod = "chat.postMessage"
	// wholeHistoryOldest asks Slack for the whole history of a channel or a thread.
	wholeHistoryOldest = "0"
)

// MissingScopeCode is the error code Slack answers a call the token's scopes do not cover with.
const MissingScopeCode = "missing_scope"

// API calls Slack's Web API with one token: the bot token, or the app-level token for OpenConnection.
type API struct {
	baseURL string
	token   string
	client  *http.Client
}

// NewAPI returns an API that posts to baseURL, which ends in a slash, with token as its bearer token, over client.
// The token is the bot token, or the app-level token for an API that only calls OpenConnection.
func NewAPI(baseURL, token string, client *http.Client) *API {
	return &API{baseURL: baseURL, token: token, client: client}
}

// Message is one message of a channel's history.
type Message struct {
	// TS is the message's timestamp, which is also its id in the channel.
	TS string `json:"ts"`
	// ThreadTS is the timestamp of the thread the message belongs to, empty outside a thread.
	ThreadTS string `json:"thread_ts"`
	// User is the Slack user id of the author.
	User string `json:"user"`
	// Subtype is set for a message that is not a plain post, such as a join or an edit.
	Subtype string `json:"subtype"`
	// BotID is set for a message a bot wrote.
	BotID string `json:"bot_id"`
	// Text is the message text as Slack delivers it.
	Text string `json:"text"`
	// LatestReply is the timestamp of the newest reply of the thread this message starts, empty for a message with none.
	LatestReply string       `json:"latest_reply"`
	Files       []File       `json:"files"`
	Attachments []Attachment `json:"attachments"`
}

// sharesMessage reports whether the message carries another message its author shared.
func (m Message) sharesMessage() bool {
	return slices.ContainsFunc(m.Attachments, func(attachment Attachment) bool { return attachment.IsShare })
}

// Attachment is what a message carries besides its text and files, such as another message shared with it.
type Attachment struct {
	// IsShare reports that the attachment is a message the author shared.
	IsShare bool `json:"is_share"`
}

// File is a file attached to a message.
type File struct {
	Name string `json:"name"`
}

// Identity is who a token belongs to.
type Identity struct {
	// TeamID is the Slack workspace the token belongs to.
	TeamID string `json:"team_id"`
	// UserID is the Slack user the token acts as.
	UserID string `json:"user_id"`
	// BotID is the bot the token belongs to, empty for a token that is not a bot's.
	BotID string `json:"bot_id"`
}

// Sender is the name and icon a post carries.
// A field left empty leaves Slack's default for the bot.
type Sender struct {
	// Username is the display name the post shows.
	Username string
	// IconEmoji is the emoji, such as `:robot_face:`, the post shows as its icon.
	IconEmoji string
}

// ChannelInfo is what Slack tells about a channel.
type ChannelInfo struct {
	// ID is the channel's Slack id.
	ID   string `json:"id"`
	Name string `json:"name"`
	// IsMember reports whether the bot is a member of the channel.
	IsMember  bool `json:"is_member"`
	IsPrivate bool `json:"is_private"`
	// Creator is the Slack user id of the user who created the channel.
	Creator    string `json:"creator"`
	IsArchived bool   `json:"is_archived"`
}

// BotUser is a bot user of the workspace and the Slack app it belongs to.
type BotUser struct {
	UserID string
	AppID  string
}

// APIError is a call Slack answered with ok false and an error code.
type APIError struct {
	// Method is the Web API method that was called.
	Method string
	// Code is the error code Slack answered.
	Code string
}

// Error returns the method and Slack's error code.
func (e *APIError) Error() string {
	return fmt.Sprintf("slack: %s refused: %s", e.Method, e.Code)
}

// RateLimitError is a call Slack refused for its rate limit.
type RateLimitError struct {
	// Method is the Web API method that was called.
	Method string
	// RetryAfter is how long Slack asks the caller to wait before the next call.
	RetryAfter time.Duration
}

// Error returns the method and the wait Slack asked for.
func (e *RateLimitError) Error() string {
	return fmt.Sprintf("slack: %s rate limited; retry after %s", e.Method, e.RetryAfter)
}

// envelope is the part of every Slack answer that says whether Slack accepted the call.
type envelope struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// createChannelAnswer is the part of a conversations.create answer that holds the channel.
type createChannelAnswer struct {
	Channel ChannelInfo `json:"channel"`
}

// historyAnswer is one page of a conversations.history answer, with the cursor of the next page.
type historyAnswer struct {
	Messages         []Message      `json:"messages"`
	HasMore          bool           `json:"has_more"`
	ResponseMetadata responseCursor `json:"response_metadata"`
}

// botInfoAnswer is the part of a bots.info answer that holds the bot's app id.
type botInfoAnswer struct {
	Bot struct {
		AppID string `json:"app_id"`
	} `json:"bot"`
}

// channelListAnswer is one page of a conversations.list or users.conversations answer, with the cursor of the next page.
type channelListAnswer struct {
	Channels         []ChannelInfo  `json:"channels"`
	ResponseMetadata responseCursor `json:"response_metadata"`
}

// userListAnswer is one page of a users.list answer, with the cursor of the next page.
type userListAnswer struct {
	Members []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Deleted bool   `json:"deleted"`
		IsBot   bool   `json:"is_bot"`
	} `json:"members"`
	ResponseMetadata responseCursor `json:"response_metadata"`
}

// userInfoAnswer is the part of a users.info answer that holds the app a bot user belongs to.
type userInfoAnswer struct {
	User struct {
		Profile struct {
			APIAppID string `json:"api_app_id"`
		} `json:"profile"`
	} `json:"user"`
}

// postAnswer is the part of a chat.postMessage answer that holds the timestamp of the post.
type postAnswer struct {
	TS string `json:"ts"`
}

// openConnectionAnswer is the part of an apps.connections.open answer that holds the WebSocket URL.
type openConnectionAnswer struct {
	URL string `json:"url"`
}

// responseCursor holds the cursor of the next page of a paginated answer.
type responseCursor struct {
	NextCursor string `json:"next_cursor"`
}

// call posts form to method and returns the body of Slack's answer once Slack accepted the call.
// Slack's rate limit comes back as a `*RateLimitError`, and its other refusals as an `*APIError`.
// No error carries the token.
func (a *API) call(ctx context.Context, method string, form url.Values) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+method, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("slack: build the %s request: %w", method, err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "Bearer "+a.token)
	httpResponse, err := a.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("slack: call %s: %w", method, err)
	}
	defer httpResponse.Body.Close()
	switch {
	case httpResponse.StatusCode == http.StatusTooManyRequests:
		return nil, &RateLimitError{Method: method, RetryAfter: retryAfter(httpResponse)}
	case httpResponse.StatusCode >= http.StatusInternalServerError:
		return nil, fmt.Errorf("slack: %s answered HTTP %d", method, httpResponse.StatusCode)
	}
	body, err := io.ReadAll(httpResponse.Body)
	if err != nil {
		return nil, fmt.Errorf("slack: read the %s answer: %w", method, err)
	}
	answer, err := decodeAnswer[envelope](method, body)
	if err != nil {
		return nil, err
	}
	if answer.OK {
		return body, nil
	}
	if answer.Error == rateLimitedCode || answer.Error == messageRateLimitedCode {
		return nil, &RateLimitError{Method: method, RetryAfter: retryAfter(httpResponse)}
	}
	return nil, &APIError{Method: method, Code: answer.Error}
}

// decodeAnswer decodes body, the answer Slack gave to method, into the shape T.
func decodeAnswer[T any](method string, body []byte) (T, error) {
	var answer T
	if err := json.Unmarshal(body, &answer); err != nil {
		return answer, fmt.Errorf("slack: decode the %s answer: %w", method, err)
	}
	return answer, nil
}

// retryAfter returns the wait the Retry-After header of httpResponse asks for, in seconds.
// When the header gives no whole number of seconds from one up, it returns defaultRetryAfter.
func retryAfter(httpResponse *http.Response) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(httpResponse.Header.Get("Retry-After")))
	if err != nil || seconds < 1 {
		return defaultRetryAfter
	}
	return time.Duration(seconds) * time.Second
}

// AuthTest checks the token and returns who it belongs to.
func (a *API) AuthTest(ctx context.Context) (Identity, error) {
	const method = "auth.test"
	body, err := a.call(ctx, method, url.Values{})
	if err != nil {
		return Identity{}, err
	}
	return decodeAnswer[Identity](method, body)
}

// BotAppID returns the id of the Slack app the bot belongs to.
// The call needs the bot scope users:read.
func (a *API) BotAppID(ctx context.Context, botID string) (string, error) {
	const method = "bots.info"
	body, err := a.call(ctx, method, url.Values{"bot": {botID}})
	if err != nil {
		return "", err
	}
	answer, err := decodeAnswer[botInfoAnswer](method, body)
	if err != nil {
		return "", err
	}
	return answer.Bot.AppID, nil
}

// CreateChannel creates a public channel called name and returns it.
func (a *API) CreateChannel(ctx context.Context, name string) (ChannelInfo, error) {
	const method = "conversations.create"
	body, err := a.call(ctx, method, url.Values{"name": {name}, "is_private": {"false"}})
	if err != nil {
		return ChannelInfo{}, err
	}
	answer, err := decodeAnswer[createChannelAnswer](method, body)
	if err != nil {
		return ChannelInfo{}, err
	}
	return answer.Channel, nil
}

// FindChannel returns the public channel called name, archived ones included.
// It reports found false when no channel has that name.
func (a *API) FindChannel(ctx context.Context, name string) (ChannelInfo, bool, error) {
	const method = "conversations.list"
	cursor := ""
	for {
		form := url.Values{
			"types":            {"public_channel"},
			"exclude_archived": {"false"},
			"limit":            {strconv.Itoa(historyPageLimit)},
		}
		if cursor != "" {
			form.Set("cursor", cursor)
		}
		body, err := a.call(ctx, method, form)
		if err != nil {
			return ChannelInfo{}, false, err
		}
		page, err := decodeAnswer[channelListAnswer](method, body)
		if err != nil {
			return ChannelInfo{}, false, err
		}
		for _, channel := range page.Channels {
			if channel.Name == name {
				return channel, true, nil
			}
		}
		cursor = page.ResponseMetadata.NextCursor
		if cursor == "" {
			return ChannelInfo{}, false, nil
		}
	}
}

// Join makes the bot a member of the public channel.
func (a *API) Join(ctx context.Context, channel string) error {
	_, err := a.call(ctx, "conversations.join", url.Values{"channel": {channel}})
	return err
}

// Invite adds the Slack user to the channel.
// A user who is already a member counts as invited.
func (a *API) Invite(ctx context.Context, channel, user string) error {
	_, err := a.call(ctx, "conversations.invite", url.Values{"channel": {channel}, "users": {user}})
	return ignoreCode(err, "already_in_channel")
}

// Rename renames the channel to name.
func (a *API) Rename(ctx context.Context, channel, name string) error {
	_, err := a.call(ctx, "conversations.rename", url.Values{"channel": {channel}, "name": {name}})
	return err
}

// Archive archives the channel.
// A channel that is already archived counts as archived.
func (a *API) Archive(ctx context.Context, channel string) error {
	_, err := a.call(ctx, "conversations.archive", url.Values{"channel": {channel}})
	return ignoreCode(err, "already_archived")
}

// OpenConnection returns a Socket Mode WebSocket URL.
// The API it runs on is built with the app-level token.
func (a *API) OpenConnection(ctx context.Context) (string, error) {
	const method = "apps.connections.open"
	body, err := a.call(ctx, method, url.Values{})
	if err != nil {
		return "", err
	}
	answer, err := decodeAnswer[openConnectionAnswer](method, body)
	if err != nil {
		return "", err
	}
	return answer.URL, nil
}

// ignoreCode turns an *APIError with the given code into nil and returns any other outcome of a call as it is.
func ignoreCode(err error, code string) error {
	if apiErr, ok := isAPIError(err); ok && apiErr.Code == code {
		return nil
	}
	return err
}

// UserInfo checks that the Slack user exists.
func (a *API) UserInfo(ctx context.Context, user string) error {
	_, err := a.call(ctx, "users.info", url.Values{"user": {user}})
	return err
}

// History returns every message of the channel posted after oldest, which is exclusive, oldest first.
func (a *API) History(ctx context.Context, channel, oldest string) ([]Message, error) {
	return a.messagePages(ctx, "conversations.history",
		url.Values{"channel": {channel}, "oldest": {oldest}, "limit": {strconv.Itoa(historyPageLimit)}})
}

// Replies returns every message of the thread started at thread posted after oldest, which is exclusive, oldest first.
// The thread's own first message is among them when its timestamp is after oldest.
func (a *API) Replies(ctx context.Context, channel, thread, oldest string) ([]Message, error) {
	return a.messagePages(ctx, "conversations.replies", url.Values{"channel": {channel}, "ts": {thread}, "oldest": {oldest}})
}

// messagePages returns every message that method returns for form, oldest first.
func (a *API) messagePages(ctx context.Context, method string, form url.Values) ([]Message, error) {
	var messages []Message
	for {
		body, err := a.call(ctx, method, form)
		if err != nil {
			return nil, err
		}
		page, err := decodeAnswer[historyAnswer](method, body)
		if err != nil {
			return nil, err
		}
		messages = append(messages, page.Messages...)
		cursor := page.ResponseMetadata.NextCursor
		if !page.HasMore || cursor == "" {
			break
		}
		form.Set("cursor", cursor)
	}
	sort.SliceStable(messages, func(i, j int) bool { return compareTS(messages[i].TS, messages[j].TS) < 0 })
	return messages, nil
}

// Latest returns the timestamp of the channel's newest message, and reports found false for an empty channel.
func (a *API) Latest(ctx context.Context, channel string) (string, bool, error) {
	const method = "conversations.history"
	body, err := a.call(ctx, method, url.Values{"channel": {channel}, "limit": {"1"}})
	if err != nil {
		return "", false, err
	}
	page, err := decodeAnswer[historyAnswer](method, body)
	if err != nil {
		return "", false, err
	}
	if len(page.Messages) == 0 {
		return "", false, nil
	}
	return page.Messages[0].TS, true, nil
}

// PostAs posts text to the channel under the sender's name and icon.
// A Sender field left empty is not sent.
// It returns nil once Slack accepted the post.
// It reads nothing more of the answer, so a post Slack accepted never reads as a failure that would post it again.
func (a *API) PostAs(ctx context.Context, channel, text string, sender Sender) error {
	_, err := a.call(ctx, postMessageMethod, postForm(channel, text, sender))
	return err
}

// PostTimestamped posts text to the channel under the sender's name and icon.
// A Sender field left empty is not sent.
// It returns the timestamp Slack gave the posted message.
func (a *API) PostTimestamped(ctx context.Context, channel, text string, sender Sender) (string, error) {
	body, err := a.call(ctx, postMessageMethod, postForm(channel, text, sender))
	if err != nil {
		return "", err
	}
	answer, err := decodeAnswer[postAnswer](postMessageMethod, body)
	if err != nil {
		return "", err
	}
	return answer.TS, nil
}

// PostThreadReply posts text to the channel as a reply in the thread started at thread, under the bot's default name.
func (a *API) PostThreadReply(ctx context.Context, channel, thread, text string) error {
	form := postForm(channel, text, Sender{})
	form.Set("thread_ts", thread)
	_, err := a.call(ctx, postMessageMethod, form)
	return err
}

// postForm returns the chat.postMessage form for a post of text to channel.
// A Sender field left empty is not sent.
func postForm(channel, text string, sender Sender) url.Values {
	form := url.Values{"channel": {channel}, "text": {text}}
	if sender.Username != "" {
		form.Set("username", sender.Username)
	}
	if sender.IconEmoji != "" {
		form.Set("icon_emoji", sender.IconEmoji)
	}
	return form
}

// BotUsersNamed returns the bot users that are not deleted and are named name, each with its app id.
// They come in listing order.
// An empty name keeps every such bot user.
// The call needs the bot scope users:read.
func (a *API) BotUsersNamed(ctx context.Context, name string) ([]BotUser, error) {
	const method = "users.list"
	var userIDs []string
	cursor := ""
	for {
		form := url.Values{"limit": {strconv.Itoa(historyPageLimit)}}
		if cursor != "" {
			form.Set("cursor", cursor)
		}
		body, err := a.call(ctx, method, form)
		if err != nil {
			return nil, err
		}
		page, err := decodeAnswer[userListAnswer](method, body)
		if err != nil {
			return nil, err
		}
		for _, member := range page.Members {
			if member.IsBot && !member.Deleted && (name == "" || member.Name == name) {
				userIDs = append(userIDs, member.ID)
			}
		}
		cursor = page.ResponseMetadata.NextCursor
		if cursor == "" {
			break
		}
	}
	bots := make([]BotUser, 0, len(userIDs))
	for _, userID := range userIDs {
		appID, err := a.UserAppID(ctx, userID)
		if err != nil {
			return nil, err
		}
		bots = append(bots, BotUser{UserID: userID, AppID: appID})
	}
	return bots, nil
}

// UserAppID returns the id of the Slack app the user's profile names, empty for a human user.
// The call needs the bot scope users:read.
func (a *API) UserAppID(ctx context.Context, userID string) (string, error) {
	const method = "users.info"
	body, err := a.call(ctx, method, url.Values{"user": {userID}})
	if err != nil {
		return "", err
	}
	answer, err := decodeAnswer[userInfoAnswer](method, body)
	if err != nil {
		return "", err
	}
	return answer.User.Profile.APIAppID, nil
}

// MemberChannels returns the public channels the bot is a member of.
// Archived channels are left out.
// Each channel carries its creator.
func (a *API) MemberChannels(ctx context.Context) ([]ChannelInfo, error) {
	const method = "users.conversations"
	var channels []ChannelInfo
	cursor := ""
	for {
		form := url.Values{
			"types":            {"public_channel"},
			"exclude_archived": {"true"},
			"limit":            {strconv.Itoa(historyPageLimit)},
		}
		if cursor != "" {
			form.Set("cursor", cursor)
		}
		body, err := a.call(ctx, method, form)
		if err != nil {
			return nil, err
		}
		page, err := decodeAnswer[channelListAnswer](method, body)
		if err != nil {
			return nil, err
		}
		channels = append(channels, page.Channels...)
		cursor = page.ResponseMetadata.NextCursor
		if cursor == "" {
			return channels, nil
		}
	}
}

// compareTS orders two Slack timestamps, which read `<seconds>.<micros>`, oldest first.
func compareTS(a, b string) int {
	secondsA, microsA, _ := strings.Cut(a, ".")
	secondsB, microsB, _ := strings.Cut(b, ".")
	if len(secondsA) != len(secondsB) {
		return len(secondsA) - len(secondsB)
	}
	if byLength := strings.Compare(secondsA, secondsB); byLength != 0 {
		return byLength
	}
	return strings.Compare(microsA, microsB)
}

// isAPIError reports whether err is or wraps an *APIError, and returns it.
func isAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	return apiErr, errors.As(err, &apiErr)
}

// isRateLimit reports whether err is or wraps a *RateLimitError, and returns it.
func isRateLimit(err error) (*RateLimitError, bool) {
	var limit *RateLimitError
	return limit, errors.As(err, &limit)
}
