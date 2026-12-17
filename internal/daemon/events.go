package daemon

import (
	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Chat and prompt events come often while an agent works. They go only to
// subscribers that ask for them (GET /events?chat=1, and a main's link to a
// node once the main asks), on a queue of their own: a burst of them can
// never fill the queue that carries status and work events.

// chatEvent reports whether an event is one only chat subscribers get.
func chatEvent(t string) bool { return t == "chat" || t == "prompt" || t == "pair" }

// addChatSubLocked adds a chat subscriber; the caller holds s.mu.
func (s *Server) addChatSubLocked(ch chan api.Event) {
	if s.chatSubs == nil {
		s.chatSubs = map[chan api.Event]struct{}{}
	}
	s.chatSubs[ch] = struct{}{}
}

// subscribe adds a subscriber to the server's events: a channel for work,
// status and other events, and with chat, a second one for chat and
// prompt events (nil without). cancel removes it.
func (s *Server) subscribe(chat bool) (events, chats chan api.Event, cancel func()) {
	events = make(chan api.Event, 64)
	s.mu.Lock()
	if s.subs == nil {
		s.subs = map[chan api.Event]struct{}{}
	}
	s.subs[events] = struct{}{}
	if chat {
		chats = make(chan api.Event, 256)
		s.addChatSubLocked(chats)
	}
	s.mu.Unlock()
	return events, chats, func() {
		s.mu.Lock()
		delete(s.subs, events)
		if chats != nil {
			delete(s.chatSubs, chats)
		}
		s.mu.Unlock()
	}
}

// subscribeChat adds a chat-only subscriber, for a node whose main asked
// for its works' chat after the link was up.
func (s *Server) subscribeChat() (chats chan api.Event, cancel func()) {
	chats = make(chan api.Event, 256)
	s.mu.Lock()
	s.addChatSubLocked(chats)
	s.mu.Unlock()
	return chats, func() {
		s.mu.Lock()
		delete(s.chatSubs, chats)
		s.mu.Unlock()
	}
}
