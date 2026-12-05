package mllm

import (
	"context"
	"slices"
	"time"
	"uuid"
)

// THIS FILE SUBJECT TO CHANGE

// ChatMessage is a [Message] but with additional metadata (for a multi-participant conversation)
//
// Is a gorm model, (without uint ID)
//
// ChatMessage API is subject to change and not stablized yet
type ChatMessage struct {
	MessageID uuid.UUID `gorm:"type:uuid;uniqueKey;default:null;" json:"message_id,omitempty"` // MessageID is unique identifier for this message
	Message             // Base Message

	// The name of user/bot who created this message
	From string `json:"from,omitempty" gorm:"default:null"`
	// Created or received at. Primary 'sort' for now
	CreatedAt time.Time `json:"created_at"`
	// Conversation thread this message belongs to
	Thread uuid.UUID `json:"thread,omitempty" gorm:"type:uuid;default:null"`
	// for non-message interweaved in convo, unused by mllm package
	Aux any `json:"-" gorm:"-"`
	Stats
}

func (m *ChatMessage) HandleChat(cr ChatResponse) error {
	m.Message = m.Add(cr.Message)
	if cr.Usage != nil && cr.Timings != nil {
		m.Stats = NewStats(cr.Usage, cr.Timings)
	} else if cr.Usage != nil {
		m.Usage = cr.Usage
	} else if cr.Timings != nil {
		m.Timings = cr.Timings
	}
	return nil
}

// ChatMessageWithID like [ChatMessage] but with numberic ID for database
type ChatMessageWithID struct {
	ID uint `json:"-" gorm:"primaryKey"` // TODO: cant json id here for [Message2.ToolCallID2] llama.cpp
	ChatMessage
}

// ChatMessagesWithID like [ChatMessages] but with numberic IDs for database
type ChatMessagesWithID []ChatMessageWithID

// ToChatMessages suitable for ToChatMessages().ToMessages()
func (c ChatMessagesWithID) ToChatMessages() ChatMessages {
	a := make(ChatMessages, len(c))
	for i := range c {
		a[i] = c[i].ChatMessage
	}
	return a
}

// ChatMessages like [Messages] but with additional metadata (multiple multi-participant conversations)
type ChatMessages []ChatMessage

// WithoutAux returns a copy of cm without any Aux messages
func (cm ChatMessages) WithoutAux() ChatMessages {
	return slices.DeleteFunc(slices.Clone(cm), func(cm ChatMessage) bool {
		return cm.Aux != nil
	})
}

// ToMessages may contain empty messages, use WithoutAux() first.
func (cm ChatMessages) ToMessages() Messages {
	a := make(Messages, len(cm))
	for i := range cm {
		a[i] = cm[i].Message
	}
	return a
}

func (cm ChatMessages) Roles() []string {
	roles := make([]string, len(cm))
	for i := range cm {
		roles[i] = cm[i].Role // might be empty if cm[i].Aux, caller can remove
	}
	return roles
}

// ToChatMessage with DefaultThread, new MessageID, new timestamp.
//
// Should be called ONCE per message immediately after stream is finished.
// (otherwise MessageID,timestamp will be different)
func (m Message) ToChatMessage(from string) *ChatMessage {
	return NewChatMessage(m, from, DefaultThread)
}

// ToThreadMessage with new MessageID, new timestamp.
//
// Should be called ONCE per message immediately after stream is finished.
// (otherwise MessageID,timestamp will be different)
func (m Message) ToThreadMessage(from string, thread uuid.UUID) *ChatMessage {
	m2 := m.ToChatMessage(from)
	m2.Thread = thread
	return m2
}

// NewChatMessage see also [Message.ToChatMessage]
// ToThreadMessage with DefaultThread, new MessageID, new timestamp.
//
// Should be called ONCE per message immediately after stream is finished.
// (otherwise MessageID,timestamp will be different)
func NewChatMessage(m Message, from string, thread uuid.UUID) *ChatMessage {
	m2 := &ChatMessage{
		Message:   m,
		From:      from,
		Thread:    thread,
		MessageID: uuid.New(),
		CreatedAt: time.Now().UTC(),
		Aux:       nil,
		Stats:     Stats{},
	}
	return m2
}

func (cm ChatMessages) TopP() *ChatMessage {
	l := len(cm)
	if l == 0 {
		return nil
	}
	return &cm[l-1]
}

func (cm ChatMessages) IndexOf(id uuid.UUID) int {
	return slices.IndexFunc(cm, func(e ChatMessage) bool {
		return e.MessageID == id
	})
}

func (cm ChatMessages) ID(id uuid.UUID) *ChatMessage {
	i := cm.IndexOf(id)
	if i < 0 {
		return nil
	}
	return &cm[i]
}

func (cm ChatMessages) Top() ChatMessage {
	l := len(cm)
	if l == 0 {
		return ChatMessage{}
	}
	return cm[l-1]
}

func (cm ChatMessages) TopRoleIndex(role string) int {
	l := len(cm)
	if l == 0 {
		return -1
	}
	l -= 1
	for i := range cm {
		if cm[l-i].Role == role {
			return l - i
			//		return cm[i]
		}
	}
	return -1
}

func (cm ChatMessages) TopRole(role string) ChatMessage {
	i := cm.TopRoleIndex(role)
	if i < 0 {
		return ChatMessage{}
	}
	return cm[i]
}

func (cm ChatMessages) TopN(n int) ChatMessages {
	l := len(cm)
	if l == 0 {
		return nil
	}
	if l <= n {
		return cm
	}
	return cm[l-n:]
}

// ChatMessageFormatter may skip a message by returning false
//
// The returned formatted messages are NEVER stored only sent
type ChatMessageFormatter = func(cm ChatMessage) ([]Message, bool)

// ToMessagesFormat returns a **temporary** convo for llm to produce a single new [Message]
// The returned convo should NEVER be stored (only sent to llm) as the Content is modified by formatter.
func (cm ChatMessages) ToMessagesFormat(fn ChatMessageFormatter) []Message {
	if fn == nil {
		fn = DefaultChatMessageFormatter
	}
	var a []Message
	for i := range cm {
		m, ok := fn(cm[i])
		if ok {
			a = append(a, m...)
		}
	}
	return a
}

// DefaultChatMessageFormatter pass through [ChatMessageFormatter]
// In a custom implementation, this might add text to Content, replace Role, or insert messages before/after.
var DefaultChatMessageFormatter = func(cm ChatMessage) ([]Message, bool) {
	return []Message{cm.Message}, true
}
var _ ChatMessageFormatter = DefaultChatMessageFormatter

// MultiChat returns a threaded ChatMessage from given ChatMessages (not Messages like [E.MultiChat2])
// (with 'from' as [E.From] in 'thread' [E.ThreadID])
//
// For Messages input see [E.MultiChat2]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) MultiChat(ctx context.Context, messages ChatMessages, think any) (ChatMessage, error) {
	x, err := e.Get(ctx, messages.ToMessages(), think)
	// still make empty chat message to hold the usage if any
	cm := *x.Message.ToThreadMessage(e.From, e.ThreadID)
	cm.Stats = x.Stats
	return cm, err
}

// MultiChat2 returns a threaded ChatMessage from given Messages (not ChatMessages like [E.MultiChat])
// (with 'from' as [E.From] in 'thread' [E.ThreadID])
//
// For ChatMessages input see [E.MultiChat]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) MultiChat2(ctx context.Context, messages Messages, think any) (ChatMessage, error) {
	x, err := e.Get(ctx, messages, think)
	cm := *x.Message.ToThreadMessage(e.From, e.ThreadID)
	cm.Stats = x.Stats
	return cm, err
}
