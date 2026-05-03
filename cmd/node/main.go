package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/3130585774/netflow/pkg/logx"
	"github.com/3130585774/netflow/pkg/nodeagent"
	"github.com/3130585774/netflow/pkg/transport"
	tcpt "github.com/3130585774/netflow/pkg/transport/tcp"
)

func main() {
	log := logx.New("[node]")
	center := flag.String("center", "http://127.0.0.1:18000", "center api")
	nodeID := flag.String("node-id", "node-1", "node id")
	nodeAddr := flag.String("node-addr", "127.0.0.1", "node addr")
	token := flag.String("token", "change-me", "admin token")
	listen := flag.String("listen", ":19000", "public listen addr")
	target := flag.String("target", "127.0.0.1:8080", "target for mvp")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	agent := &nodeagent.Agent{CenterURL: *center, NodeID: *nodeID, NodeAddr: *nodeAddr, Token: *token, Interval: 10 * time.Second}
	go func() {
		for {
			err := agent.Run(ctx)
			if err == nil || ctx.Err() != nil {
				return
			}
			log.Printf("register failed: %v; retry in 3s", err)
			time.Sleep(3 * time.Second)
		}
	}()

	var tr transport.Transport = tcpt.New()
	log.Printf("transport=%s forwarding %s -> %s", tr.Name(), *listen, *target)
	if err := tr.Serve(ctx, transport.ForwardRequest{ListenAddr: *listen, TargetAddr: *target}); err != nil {
		fmt.Println(err)
	}
}
