package plugin

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

const defaultHookTimeout = 5 * time.Second

type registeredHook struct {
	pluginID string
	topic    HookTopic
	handler  HookHandler
}

type hookBus struct {
	mu    sync.RWMutex
	hooks map[HookTopic][]registeredHook
}

func newHookBus() *hookBus {
	return &hookBus{hooks: map[HookTopic][]registeredHook{}}
}

func (b *hookBus) add(pluginID string, topic HookTopic, fn HookHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hooks[topic] = append(b.hooks[topic], registeredHook{
		pluginID: pluginID,
		topic:    topic,
		handler:  fn,
	})
}

func (b *hookBus) dispatch(ctx context.Context, ev *HookEvent, isEnabled func(pluginID string) bool) error {
	if ev == nil {
		return nil
	}
	b.mu.RLock()
	list := append([]registeredHook(nil), b.hooks[ev.Topic]...)
	b.mu.RUnlock()

	for _, item := range list {
		if isEnabled != nil && !isEnabled(item.pluginID) {
			continue
		}
		if err := runHookSafely(ctx, item, ev); err != nil {
			log.Printf("plugin %s hook %s error: %v", item.pluginID, ev.Topic, err)
		}
	}
	return nil
}

func runHookSafely(parent context.Context, item registeredHook, ev *HookEvent) (retErr error) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, defaultHookTimeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			retErr = fmt.Errorf("panic: %v", r)
		}
	}()
	return item.handler(ctx, ev)
}
