package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/relay"
	"github.com/3130585774/netflow/pkg/transport"
	"github.com/3130585774/netflow/pkg/tunnelproto"
)

// RelayStats tracks live per-tunnel client metrics displayed in TUI and logs.
type RelayStats struct {
	StandbyConns atomic.Int64
	ActiveConns  atomic.Int64
	TotalConns   atomic.Int64
	RxBytes      atomic.Int64
	TxBytes      atomic.Int64
}

// TunnelRelay maintains an adaptive warm standby pool for a single tunnel.
// Whenever a standby connection is promoted into an active relay, a replacement
// standby slot is immediately spawned (bounded by maxPool) so bursts of public
// connections experience zero wait time.
type TunnelRelay struct {
	Tunnel           proto.TunnelInfo
	TransportName    string
	NodeAddr         string
	TLSConfig        *tls.Config
	Target           string
	MinPool          int
	MaxPool          int
	Verbose          bool
	Stats            RelayStats
	standbyOrDialing atomic.Int64
}

func (tr *TunnelRelay) Run(ctx context.Context) {
	minPool := tr.MinPool
	if minPool <= 0 {
		minPool = 4
	}
	maxPool := tr.MaxPool
	if maxPool < minPool {
		maxPool = minPool * 4
	}
	// Semaphore bounds total concurrent workers (standby + active) per tunnel.
	sem := make(chan struct{}, maxPool)
	replenish := make(chan struct{}, maxPool)

	spawnWorker := func() bool {
		select {
		case sem <- struct{}{}:
			tr.standbyOrDialing.Add(1)
			go func() {
				defer func() { <-sem }()
				tr.runOneConn(ctx, replenish)
			}()
			return true
		default:
			return false
		}
	}

	topUp := func() {
		for int(tr.standbyOrDialing.Load()) < minPool {
			if !spawnWorker() {
				return
			}
		}
	}

	topUp()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-replenish:
			topUp()
		case <-ticker.C:
			topUp()
		}
	}
}

func (tr *TunnelRelay) runOneConn(ctx context.Context, replenish chan<- struct{}) {
	holdingStandbySlot := true
	defer func() {
		if holdingStandbySlot {
			tr.standbyOrDialing.Add(-1)
		}
	}()
	onPromoted := func() {
		if holdingStandbySlot {
			holdingStandbySlot = false
			tr.standbyOrDialing.Add(-1)
		}
		select {
		case replenish <- struct{}{}:
		default:
		}
	}

	backoff := 250 * time.Millisecond
	for ctx.Err() == nil {
		promoted, err := tr.serveOneConn(ctx, onPromoted)
		if err != nil && ctx.Err() == nil {
			if tr.Verbose && !errors.Is(err, io.EOF) {
				fmt.Fprintf(os.Stderr, "tunnel %s (%s): %v\n", tr.Tunnel.TunnelID, tr.TransportName, err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
			continue
		}
		if promoted {
			return
		}
		backoff = 250 * time.Millisecond
	}
}

func (tr *TunnelRelay) serveOneConn(ctx context.Context, onPromoted func()) (bool, error) {
	plugin, err := transport.Get(tr.TransportName)
	if err != nil {
		return false, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	rawConn, err := plugin.Dial(dialCtx, tr.NodeAddr, tr.TLSConfig)
	cancel()
	if err != nil {
		return false, err
	}
	defer rawConn.Close()
	relay.TuneConn(rawConn)

	conn, err := tunnelproto.ClientHandshake(rawConn, tr.Tunnel.TunnelID, tr.Tunnel.TenantID, tr.Tunnel.NodeID, tr.Tunnel.TunnelSecret)
	if err != nil {
		return false, err
	}

	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)

	tr.Stats.StandbyConns.Add(1)
	reader := bufio.NewReader(conn)
	cmd, err := tunnelproto.ReadCommand(reader)
	tr.Stats.StandbyConns.Add(-1)
	if err != nil {
		return false, err
	}

	// Release standby slot and trigger immediate replacement before serving session.
	onPromoted()

	tr.Stats.ActiveConns.Add(1)
	tr.Stats.TotalConns.Add(1)
	defer tr.Stats.ActiveConns.Add(-1)

	switch cmd {
	case tunnelproto.CmdStartTCP:
		return true, tr.serveTCPRelay(ctx, conn, reader)
	case tunnelproto.CmdStartUDPSession:
		return true, tr.serveUDPSessionRelay(ctx, conn, reader)
	case tunnelproto.CmdStartUDP:
		return true, tr.serveLegacyUDPRelay(conn, reader)
	default:
		return true, fmt.Errorf("unexpected node message: %q", cmd)
	}
}

func (tr *TunnelRelay) serveTCPRelay(ctx context.Context, conn net.Conn, reader io.Reader) error {
	local, err := net.DialTimeout("tcp", tr.Target, 5*time.Second)
	if err != nil {
		return err
	}
	defer local.Close()
	relay.TuneConn(local)
	res := relay.PipeBidirectional(ctx, local, conn, reader, nil)
	tr.Stats.TxBytes.Add(res.AtoB)
	tr.Stats.RxBytes.Add(res.BtoA)
	return nil
}

func (tr *TunnelRelay) serveUDPSessionRelay(ctx context.Context, conn net.Conn, reader io.Reader) error {
	local, err := net.DialTimeout("udp", tr.Target, 5*time.Second)
	if err != nil {
		return err
	}
	defer local.Close()

	sCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{}, 2)

	go func() {
		defer func() {
			cancel()
			done <- struct{}{}
		}()
		for sCtx.Err() == nil {
			pkt, err := tunnelproto.ReadFrame(reader)
			if err != nil {
				return
			}
			if len(pkt) == 0 {
				continue
			}
			if _, err := local.Write(pkt); err != nil {
				return
			}
			tr.Stats.RxBytes.Add(int64(len(pkt)))
		}
	}()

	go func() {
		defer func() {
			cancel()
			done <- struct{}{}
		}()
		bufPtr := relay.GetUDPBuffer()
		defer relay.PutUDPBuffer(bufPtr)
		buf := *bufPtr
		for sCtx.Err() == nil {
			_ = local.SetReadDeadline(time.Now().Add(65 * time.Second))
			n, err := local.Read(buf)
			if err != nil {
				return
			}
			if err := tunnelproto.WriteFrame(conn, buf[:n]); err != nil {
				return
			}
			tr.Stats.TxBytes.Add(int64(n))
		}
	}()

	select {
	case <-done:
	case <-ctx.Done():
	}
	return nil
}

func (tr *TunnelRelay) serveLegacyUDPRelay(conn net.Conn, reader io.Reader) error {
	packet, err := tunnelproto.ReadFrame(reader)
	if err != nil {
		return err
	}
	local, err := net.DialTimeout("udp", tr.Target, 5*time.Second)
	if err != nil {
		return err
	}
	defer local.Close()
	if _, err := local.Write(packet); err != nil {
		return err
	}
	tr.Stats.RxBytes.Add(int64(len(packet)))
	_ = local.SetReadDeadline(time.Now().Add(2 * time.Second))
	bufPtr := relay.GetUDPBuffer()
	defer relay.PutUDPBuffer(bufPtr)
	buf := *bufPtr
	n, err := local.Read(buf)
	if err != nil {
		return tunnelproto.WriteFrame(conn, nil)
	}
	tr.Stats.TxBytes.Add(int64(n))
	return tunnelproto.WriteFrame(conn, buf[:n])
}
