package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"raah-daro/internal/policy"
)

// ErrDaemonNotRunning indicates the daemon Unix socket is missing or refusing connections.
var ErrDaemonNotRunning = errors.New("raah-daro daemon is not running")

// Client queries and controls a running Raah-Daro daemon over its local Unix socket.
type Client struct {
	socketPath string
	httpClient *http.Client
}

// NewClient constructs a Unix socket API client for socketPath.
func NewClient(socketPath string) *Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		socketPath: socketPath,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   5 * time.Second,
		},
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, respOut any) error {
	if _, err := os.Stat(c.socketPath); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w (socket %s not found)", ErrDaemonNotRunning, c.socketPath)
		}
	}

	var bodyReader io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("failed to encode request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if isSocketDownErr(err) {
			return fmt.Errorf("%w (%v)", ErrDaemonNotRunning, err)
		}
		return err
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errPayload ErrorResponse
		if json.Unmarshal(rawBody, &errPayload) == nil && errPayload.Error != "" {
			return errors.New(errPayload.Error)
		}
		return fmt.Errorf("daemon API returned HTTP %d", resp.StatusCode)
	}

	if respOut != nil {
		if err := json.Unmarshal(rawBody, respOut); err != nil {
			return fmt.Errorf("failed to decode API response: %w", err)
		}
	}
	return nil
}

func isSocketDownErr(err error) bool {
	if os.IsNotExist(err) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if errors.Is(opErr.Err, syscall.ENOENT) || errors.Is(opErr.Err, syscall.ECONNREFUSED) {
			return true
		}
	}
	return false
}

// GetStatus fetches live daemon status and totals.
func (c *Client) GetStatus(ctx context.Context) (*StatusResponse, error) {
	var out StatusResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPaths fetches active path metrics and outbound connector states.
func (c *Client) GetPaths(ctx context.Context) (*PathsResponse, error) {
	var out PathsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/paths", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPeers fetches configured peers from the daemon's peer store.
func (c *Client) GetPeers(ctx context.Context) (*PeersResponse, error) {
	var out PeersResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/peers", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemovePeer removes a peer and immediately revokes its active tunnel sessions.
func (c *Client) RemovePeer(ctx context.Context, nodeID string) (*PeerRemoveResponse, error) {
	var out PeerRemoveResponse
	req := PeerRemoveRequest{NodeID: nodeID}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/peers/remove", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetMappings fetches port mapping rules and live transfer metrics.
func (c *Client) GetMappings(ctx context.Context) (*MappingsResponse, error) {
	var out MappingsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/mappings", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPolicy fetches active owner routing policy and router state.
func (c *Client) GetPolicy(ctx context.Context) (*PolicyResponse, error) {
	var out PolicyResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/policy", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetPolicyMode updates the routing mode on behalf of the owner.
func (c *Client) SetPolicyMode(ctx context.Context, mode policy.Mode) (*PolicyResponse, error) {
	var out PolicyResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/policy/mode", PolicyModeRequest{Mode: mode}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetPolicyPin pins or unpins routing on behalf of the owner.
func (c *Client) SetPolicyPin(ctx context.Context, req PolicyPinRequest) (*PolicyResponse, error) {
	var out PolicyResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/policy/pin", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetPathDrain marks or unmarks a path ID as drained.
func (c *Client) SetPathDrain(ctx context.Context, pathID string, drain bool) (*PolicyResponse, error) {
	var out PolicyResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/paths/drain", PathDrainRequest{PathID: pathID, Drain: drain}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetTransports lists transport registry specs and live availability telemetry.
func (c *Client) GetTransports(ctx context.Context) (*TransportsResponse, error) {
	var out TransportsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/transports", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateTransport mutates a transport carrier's owner enabled/eligibility/role settings.
func (c *Client) UpdateTransport(ctx context.Context, req TransportUpdateRequest) (*TransportsResponse, error) {
	// A pre-v7 daemon handles enabled and real_traffic independently.
	// Send explicit scopes only when that compatibility path is needed.
	if req.Enabled != nil && req.EligibleFor == nil {
		list, err := c.GetTransports(ctx)
		if err != nil {
			return nil, err
		}
		for _, entry := range list.Transports {
			if strings.EqualFold(entry.Spec.Name, strings.TrimSpace(req.Name)) && entry.DisplayName == "" {
				scopes := entry.Spec.EligibleFor
				scopes.RealTraffic = *req.Enabled
				req.EligibleFor = &scopes
				break
			}
		}
	}
	var out TransportsResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/transports/update", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetEvents fetches recent tunnel topology/failover/health events and peer reachability state.
func (c *Client) GetEvents(ctx context.Context, sinceSeq uint64, limit int) (*EventsResponse, error) {
	var out EventsResponse
	path := "/v1/events?since_seq=" + strconv.FormatUint(sinceSeq, 10)
	if limit > 0 {
		path += "&limit=" + strconv.Itoa(limit)
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetLogs fetches recent secret-redacted daemon log entries.
func (c *Client) GetLogs(ctx context.Context, tail int) (*LogsResponse, error) {
	if tail <= 0 {
		tail = 50
	}
	var out LogsResponse
	path := "/v1/logs?tail=" + strconv.Itoa(tail)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetDoctor fetches read-only daemon diagnostic check results.
func (c *Client) GetDoctor(ctx context.Context) (*DoctorResponse, error) {
	var out DoctorResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/doctor", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AddMapping persists and hot-binds a new port forwarding mapping in the running daemon.
func (c *Client) AddMapping(ctx context.Context, req MappingAddRequest) (*MappingMutateResponse, error) {
	var out MappingMutateResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/mappings/add", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AddMappingsBatch atomically persists and hot-binds multiple port forwarding mappings in the running daemon.
func (c *Client) AddMappingsBatch(ctx context.Context, req MappingBatchAddRequest) (*MappingBatchMutateResponse, error) {
	var out MappingBatchMutateResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/mappings/batch", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateMappingLimits adjusts per-port quota and Mbps cap and hot-applies it on running ingress.
func (c *Client) UpdateMappingLimits(ctx context.Context, req MappingLimitsRequest) (*MappingMutateResponse, error) {
	var out MappingMutateResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/mappings/limits", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveMapping deletes a port forwarding mapping by ID and unbinds its live ingress listener.
func (c *Client) RemoveMapping(ctx context.Context, id string) (*MappingMutateResponse, error) {
	var out MappingMutateResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/mappings/remove", MappingRemoveRequest{ID: id}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetMetrics fetches Prometheus text exposition output from the daemon.
func (c *Client) GetMetrics(ctx context.Context) (string, error) {
	if _, err := os.Stat(c.socketPath); err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%w (socket %s not found)", ErrDaemonNotRunning, c.socketPath)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/metrics", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if isSocketDownErr(err) {
			return "", fmt.Errorf("%w (%v)", ErrDaemonNotRunning, err)
		}
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("daemon metrics returned HTTP %d", resp.StatusCode)
	}
	return string(raw), nil
}
