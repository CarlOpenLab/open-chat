package mesh

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	heartbeatInterval = 20 * time.Second
	heartbeatTimeout  = 60 * time.Second
	writeTimeout      = 10 * time.Second
	maxFrameBytes     = 8 << 20
	initialBackoff    = 1 * time.Second
	maxBackoff        = 30 * time.Second
)

// RPCHandler executes an inbound Host API rpc_req on the local node.
type RPCHandler func(ctx context.Context, env Envelope, req RPCRequestPayload) (result any, errCode string, err error)

// PermHandler handles an inbound perm_req from a remote executor node on the caller node.
type PermHandler func(ctx context.Context, env Envelope, req PermReqPayload)

// CancelHandler handles an inbound cancel frame on the executor node.
type CancelHandler func(ctx context.Context, env Envelope, req CancelPayload)

// EventHandler receives streamed event frames for a subscribed traceId.
type EventHandler func(env Envelope, ev EventPayload)

// ClientOptions configures a mesh.Client.
type ClientOptions struct {
	Config           Config
	NodeInfoProvider func() NodeInfo
	OnRPC            RPCHandler
	OnPermReq        PermHandler
	OnCancel         CancelHandler
	OnNodesUpdate    func([]NodeInfo)
	OnStatusChange   func(ClientStatus)
}

// Client maintains the persistent WebSocket connection to cc-admin /ws/mesh.
type Client struct {
	opts ClientOptions

	mu           sync.RWMutex
	conn         *websocket.Conn
	writeMu      sync.Mutex
	connected    bool
	lastError    string
	lastActivity time.Time
	nodes        []NodeInfo

	pendingMu  sync.Mutex
	pendingRPC map[string]chan RPCResponsePayload
	pendingPrm map[string]chan PermResPayload

	subMu       sync.RWMutex
	eventSubs   map[string]EventHandler
	downstream  map[string]map[string]struct{} // traceId -> set of downstream nodeIds

	stopOnce sync.Once
	cancel   context.CancelFunc
	done     chan struct{}
}

// NewClient constructs a mesh client (call Start to begin connecting).
func NewClient(opts ClientOptions) *Client {
	opts.Config = opts.Config.Normalize()
	return &Client{
		opts:       opts,
		pendingRPC: make(map[string]chan RPCResponsePayload),
		pendingPrm: make(map[string]chan PermResPayload),
		eventSubs:  make(map[string]EventHandler),
		downstream: make(map[string]map[string]struct{}),
		done:       make(chan struct{}),
	}
}

// Start launches the background connection and exponential-backoff reconnect loop.
func (c *Client) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	go c.runLoop(ctx)
}

// Close shuts down the mesh client and releases its WebSocket connection.
func (c *Client) Close() {
	c.stopOnce.Do(func() {
		if c.cancel != nil {
			c.cancel()
		}
		c.closeActiveConn("client shutting down")
		<-c.done
	})
}

// Config returns the normalized mesh configuration.
func (c *Client) Config() Config {
	return c.opts.Config
}

// Status returns a snapshot of the client's connection status.
func (c *Client) Status() ClientStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	onlinePeers := 0
	for _, n := range c.nodes {
		if n.Status == StatusOnline && n.NodeID != c.opts.Config.NodeID {
			onlinePeers++
		}
	}
	return ClientStatus{
		Enabled:   c.opts.Config.Enabled,
		Connected: c.connected,
		NodeID:    c.opts.Config.NodeID,
		NodeName:  c.opts.Config.NodeName,
		RelayURL:  c.opts.Config.RelayURL,
		LastError: c.lastError,
		PeerCount: onlinePeers,
	}
}

// Nodes returns all cluster nodes reported by the relay.
func (c *Client) Nodes() []NodeInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]NodeInfo(nil), c.nodes...)
}

// OnlineNodes returns only currently online nodes.
func (c *Client) OnlineNodes() []NodeInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]NodeInfo, 0, len(c.nodes))
	for _, n := range c.nodes {
		if n.Status == StatusOnline {
			out = append(out, n)
		}
	}
	return out
}

// NodeByID looks up a node in the local cluster cache.
func (c *Client) NodeByID(nodeID string) (NodeInfo, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, n := range c.nodes {
		if n.NodeID == nodeID {
			return n, true
		}
	}
	return NodeInfo{}, false
}

// SubscribeEvents registers a callback for streamed event frames belonging to traceID.
func (c *Client) SubscribeEvents(traceID string, fn EventHandler) {
	if traceID == "" || fn == nil {
		return
	}
	c.subMu.Lock()
	c.eventSubs[traceID] = fn
	c.subMu.Unlock()
}

// UnsubscribeEvents removes the event listener for traceID.
func (c *Client) UnsubscribeEvents(traceID string) {
	c.subMu.Lock()
	delete(c.eventSubs, traceID)
	delete(c.downstream, traceID)
	c.subMu.Unlock()
}

func (c *Client) trackDownstream(traceID, targetNode string) {
	if traceID == "" || targetNode == "" {
		return
	}
	c.subMu.Lock()
	if c.downstream[traceID] == nil {
		c.downstream[traceID] = make(map[string]struct{})
	}
	c.downstream[traceID][targetNode] = struct{}{}
	c.subMu.Unlock()
}

// DownstreamNodes returns all target nodes invoked under traceID (for cascading cancel).
func (c *Client) DownstreamNodes(traceID string) []string {
	c.subMu.RLock()
	defer c.subMu.RUnlock()
	set := c.downstream[traceID]
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	return out
}

// CallRPC invokes a Host API method on targetNode through the cc-admin relay.
func (c *Client) CallRPC(ctx context.Context, targetNode, method string, args ...any) (json.RawMessage, error) {
	targetNode = strings.TrimSpace(targetNode)
	if targetNode == "" {
		return nil, &CodedError{Code: ErrInvalidFrame, Message: "target nodeId is required"}
	}
	if targetNode == c.opts.Config.NodeID {
		return nil, &CodedError{Code: ErrLoopDetected, Message: "cannot delegate RPC to self"}
	}

	cc, hasCC := CallContextFrom(ctx)
	traceID := cc.TraceID
	if traceID == "" {
		traceID = NewTraceID()
	}
	nextHop := cc.Hop + 1
	visited := append([]string(nil), cc.VisitedNodes...)
	if !hasCC || len(visited) == 0 {
		visited = []string{c.opts.Config.NodeID}
	} else if visited[len(visited)-1] != c.opts.Config.NodeID {
		visited = append(visited, c.opts.Config.NodeID)
	}

	if code, err := CheckHopAndLoop(targetNode, nextHop, c.opts.Config.MaxHops, visited); err != nil {
		return nil, &CodedError{Code: code, Message: err.Error()}
	}

	rawArgs := make([]json.RawMessage, 0, len(args))
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return nil, fmt.Errorf("marshal rpc arg: %w", err)
		}
		rawArgs = append(rawArgs, b)
	}
	payload, err := json.Marshal(RPCRequestPayload{
		Method: method,
		Args:   rawArgs,
	})
	if err != nil {
		return nil, err
	}

	reqID := NewFrameID("rpc")
	ch := make(chan RPCResponsePayload, 1)
	c.pendingMu.Lock()
	c.pendingRPC[reqID] = ch
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pendingRPC, reqID)
		c.pendingMu.Unlock()
	}()

	c.trackDownstream(traceID, targetNode)

	err = c.Send(ctx, Envelope{
		Type:         FrameRPCReq,
		ID:           reqID,
		From:         c.opts.Config.NodeID,
		To:           targetNode,
		TraceID:      traceID,
		Hop:          nextHop,
		VisitedNodes: visited,
		Payload:      payload,
	})
	if err != nil {
		return nil, err
	}

	select {
	case res := <-ch:
		if res.Error != "" {
			code := res.Code
			if code == "" {
				code = ErrInternal
			}
			return nil, &CodedError{Code: code, Message: res.Error}
		}
		return res.Result, nil
	case <-ctx.Done():
		return nil, &CodedError{Code: ErrTimeout, Message: ctx.Err().Error()}
	}
}

// SendEvent forwards a streamed host.Push event back to callerNode.
func (c *Client) SendEvent(ctx context.Context, callerNode, traceID string, ev EventPayload) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return c.Send(ctx, Envelope{
		Type:    FrameEvent,
		From:    c.opts.Config.NodeID,
		To:      callerNode,
		TraceID: traceID,
		Payload: payload,
	})
}

// RequestPermission sends a perm_req to callerNode and waits for the user's PermResPayload.
func (c *Client) RequestPermission(ctx context.Context, callerNode, traceID string, req PermReqPayload) (PermResPayload, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return PermResPayload{}, err
	}
	reqID := req.RequestID
	if reqID == "" {
		reqID = NewFrameID("perm")
		req.RequestID = reqID
	}
	ch := make(chan PermResPayload, 1)
	c.pendingMu.Lock()
	c.pendingPrm[reqID] = ch
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pendingPrm, reqID)
		c.pendingMu.Unlock()
	}()

	if err := c.Send(ctx, Envelope{
		Type:    FramePermReq,
		ID:      reqID,
		From:    c.opts.Config.NodeID,
		To:      callerNode,
		TraceID: traceID,
		Payload: payload,
	}); err != nil {
		return PermResPayload{}, err
	}

	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return PermResPayload{RequestID: reqID, Approved: false, Reason: ctx.Err().Error()}, ctx.Err()
	}
}

// SendPermResponse replies to a remote node's perm_req with the user's decision.
func (c *Client) SendPermResponse(ctx context.Context, executorNode, reqID, traceID string, res PermResPayload) error {
	payload, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return c.Send(ctx, Envelope{
		Type:    FramePermRes,
		ID:      reqID,
		From:    c.opts.Config.NodeID,
		To:      executorNode,
		TraceID: traceID,
		Payload: payload,
	})
}

// SendCancel cancels a task on targetNode and propagates along traceId.
func (c *Client) SendCancel(ctx context.Context, targetNode, traceID string, cancelReq CancelPayload) error {
	payload, err := json.Marshal(cancelReq)
	if err != nil {
		return err
	}
	return c.Send(ctx, Envelope{
		Type:    FrameCancel,
		ID:      NewFrameID("cancel"),
		From:    c.opts.Config.NodeID,
		To:      targetNode,
		TraceID: traceID,
		Payload: payload,
	})
}

// RefreshRegistration pushes updated NodeInfo (e.g. after agents or settings change).
func (c *Client) RefreshRegistration(ctx context.Context) error {
	if c.opts.NodeInfoProvider == nil {
		return nil
	}
	payload, err := json.Marshal(RegisterPayload{Node: c.opts.NodeInfoProvider()})
	if err != nil {
		return err
	}
	return c.Send(ctx, Envelope{
		Type:    FrameRegister,
		ID:      NewFrameID("reg"),
		From:    c.opts.Config.NodeID,
		Payload: payload,
	})
}

// Send marshals and writes an Envelope to the active WebSocket connection.
func (c *Client) Send(ctx context.Context, env Envelope) error {
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()
	if conn == nil {
		return &CodedError{Code: ErrNodeOffline, Message: "mesh client is not connected to relay"}
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, data)
}

func (c *Client) runLoop(ctx context.Context) {
	defer close(c.done)
	backoff := initialBackoff

	for {
		if ctx.Err() != nil {
			return
		}
		err := c.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		c.setDisconnected(err)
		log.Printf("[mesh] disconnected from %s (%v); reconnecting in %s", c.opts.Config.RelayURL, err, backoff)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (c *Client) connectAndServe(ctx context.Context) error {
	relayURL := strings.TrimSpace(c.opts.Config.RelayURL)
	if relayURL == "" {
		return errors.New("mesh relayUrl is empty")
	}
	headers := http.Header{}
	if token := strings.TrimSpace(c.opts.Config.Token); token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, relayURL, &websocket.DialOptions{
		HTTPHeader: headers,
	})
	dialCancel()
	if err != nil {
		return err
	}
	conn.SetReadLimit(maxFrameBytes)

	c.mu.Lock()
	c.conn = conn
	c.lastActivity = time.Now()
	c.mu.Unlock()

	defer func() {
		c.closeActiveConn("session ended")
		c.failAllPending("connection closed")
	}()

	// Send initial register frame.
	var info NodeInfo
	if c.opts.NodeInfoProvider != nil {
		info = c.opts.NodeInfoProvider()
	} else {
		info = NodeInfo{
			NodeID:           c.opts.Config.NodeID,
			NodeName:         c.opts.Config.NodeName,
			Tags:             c.opts.Config.Tags,
			PermissionPolicy: c.opts.Config.RemotePermissionPolicy,
			Status:           StatusOnline,
		}
	}
	regPayload, _ := json.Marshal(RegisterPayload{Node: info})
	if err := c.Send(ctx, Envelope{
		Type:    FrameRegister,
		ID:      NewFrameID("reg"),
		From:    info.NodeID,
		Payload: regPayload,
	}); err != nil {
		return fmt.Errorf("send register: %w", err)
	}

	c.setConnected()

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go c.heartbeatLoop(hbCtx, conn)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		c.mu.Lock()
		c.lastActivity = time.Now()
		c.mu.Unlock()

		var env Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			log.Printf("[mesh] invalid frame JSON: %v", err)
			continue
		}
		c.dispatchFrame(ctx, env)
	}
}

func (c *Client) heartbeatLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.mu.RLock()
			last := c.lastActivity
			cur := c.conn
			c.mu.RUnlock()
			if cur != conn {
				return
			}
			if time.Since(last) > heartbeatTimeout {
				log.Printf("[mesh] heartbeat timeout (>%s), closing connection", heartbeatTimeout)
				_ = conn.Close(websocket.StatusGoingAway, "heartbeat timeout")
				return
			}
			_ = c.Send(ctx, Envelope{
				Type: FramePing,
				ID:   NewFrameID("ping"),
				From: c.opts.Config.NodeID,
			})
		}
	}
}

func (c *Client) dispatchFrame(ctx context.Context, env Envelope) {
	switch env.Type {
	case FramePong:
		return

	case FramePing:
		_ = c.Send(ctx, Envelope{
			Type: FramePong,
			ID:   env.ID,
			From: c.opts.Config.NodeID,
		})

	case FrameRegisterAck:
		var ack RegisterAckPayload
		if json.Unmarshal(env.Payload, &ack) == nil {
			c.updateNodes(ack.Nodes)
		}

	case FrameNodesUpdate:
		var upd NodesUpdatePayload
		if json.Unmarshal(env.Payload, &upd) == nil {
			c.updateNodes(upd.Nodes)
		}

	case FrameRPCRes:
		var res RPCResponsePayload
		if json.Unmarshal(env.Payload, &res) == nil {
			c.pendingMu.Lock()
			ch := c.pendingRPC[env.ID]
			c.pendingMu.Unlock()
			if ch != nil {
				select {
				case ch <- res:
				default:
				}
			}
		}

	case FrameRPCReq:
		go c.handleInboundRPC(ctx, env)

	case FrameEvent:
		var ev EventPayload
		if json.Unmarshal(env.Payload, &ev) == nil {
			c.subMu.RLock()
			fn := c.eventSubs[env.TraceID]
			c.subMu.RUnlock()
			if fn != nil {
				fn(env, ev)
			}
		}

	case FramePermReq:
		var req PermReqPayload
		if json.Unmarshal(env.Payload, &req) == nil && c.opts.OnPermReq != nil {
			go c.opts.OnPermReq(ctx, env, req)
		}

	case FramePermRes:
		var res PermResPayload
		if json.Unmarshal(env.Payload, &res) == nil {
			key := env.ID
			if res.RequestID != "" {
				key = res.RequestID
			}
			c.pendingMu.Lock()
			ch := c.pendingPrm[key]
			if ch == nil && env.ID != "" {
				ch = c.pendingPrm[env.ID]
			}
			c.pendingMu.Unlock()
			if ch != nil {
				select {
				case ch <- res:
				default:
				}
			}
		}

	case FrameCancel:
		var req CancelPayload
		_ = json.Unmarshal(env.Payload, &req)
		// Cascade cancel to any downstream nodes invoked under the same traceId.
		for _, child := range c.DownstreamNodes(env.TraceID) {
			_ = c.SendCancel(ctx, child, env.TraceID, req)
		}
		if c.opts.OnCancel != nil {
			go c.opts.OnCancel(ctx, env, req)
		}
	}
}

func (c *Client) handleInboundRPC(ctx context.Context, env Envelope) {
	if c.opts.OnRPC == nil {
		c.replyRPCError(ctx, env, ErrInternal, "node RPC handler not configured")
		return
	}
	var req RPCRequestPayload
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		c.replyRPCError(ctx, env, ErrInvalidFrame, "invalid rpc_req payload")
		return
	}
	callCtx := WithCallContext(ctx, CallContext{
		TraceID:      env.TraceID,
		Hop:          env.Hop,
		VisitedNodes: env.VisitedNodes,
		CallerNode:   env.From,
	})
	result, errCode, err := c.opts.OnRPC(callCtx, env, req)
	if err != nil {
		if errCode == "" {
			errCode = ErrorCodeOf(err)
		}
		c.replyRPCError(ctx, env, errCode, err.Error())
		return
	}
	rawResult, err := json.Marshal(result)
	if err != nil {
		c.replyRPCError(ctx, env, ErrInternal, err.Error())
		return
	}
	payload, _ := json.Marshal(RPCResponsePayload{Result: rawResult})
	_ = c.Send(ctx, Envelope{
		Type:    FrameRPCRes,
		ID:      env.ID,
		From:    c.opts.Config.NodeID,
		To:      env.From,
		TraceID: env.TraceID,
		Payload: payload,
	})
}

func (c *Client) replyRPCError(ctx context.Context, env Envelope, code, msg string) {
	payload, _ := json.Marshal(RPCResponsePayload{
		Error: msg,
		Code:  code,
	})
	_ = c.Send(ctx, Envelope{
		Type:    FrameRPCRes,
		ID:      env.ID,
		From:    c.opts.Config.NodeID,
		To:      env.From,
		TraceID: env.TraceID,
		Payload: payload,
	})
}

func (c *Client) updateNodes(nodes []NodeInfo) {
	c.mu.Lock()
	c.nodes = append([]NodeInfo(nil), nodes...)
	c.mu.Unlock()
	if c.opts.OnNodesUpdate != nil {
		c.opts.OnNodesUpdate(c.Nodes())
	}
	if c.opts.OnStatusChange != nil {
		c.opts.OnStatusChange(c.Status())
	}
}

func (c *Client) setConnected() {
	c.mu.Lock()
	c.connected = true
	c.lastError = ""
	c.mu.Unlock()
	if c.opts.OnStatusChange != nil {
		c.opts.OnStatusChange(c.Status())
	}
}

func (c *Client) setDisconnected(err error) {
	c.mu.Lock()
	c.connected = false
	if err != nil {
		c.lastError = err.Error()
	}
	c.mu.Unlock()
	if c.opts.OnStatusChange != nil {
		c.opts.OnStatusChange(c.Status())
	}
}

func (c *Client) closeActiveConn(reason string) {
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.connected = false
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close(websocket.StatusNormalClosure, reason)
	}
}

func (c *Client) failAllPending(reason string) {
	c.pendingMu.Lock()
	for id, ch := range c.pendingRPC {
		select {
		case ch <- RPCResponsePayload{Error: reason, Code: ErrNodeOffline}:
		default:
		}
		delete(c.pendingRPC, id)
	}
	for id, ch := range c.pendingPrm {
		select {
		case ch <- PermResPayload{RequestID: id, Approved: false, Reason: reason}:
		default:
		}
		delete(c.pendingPrm, id)
	}
	c.pendingMu.Unlock()
}

// NewTraceID creates a unique traceId for cross-machine call chains.
func NewTraceID() string {
	return NewFrameID("tr")
}

// NewFrameID creates a short unique identifier with the given prefix.
func NewFrameID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}
