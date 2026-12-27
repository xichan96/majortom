package core

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestPrewarmGatewayConnects(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- struct{}{}
			_ = conn.Close()
		}
	}()
	prewarmGateway(context.Background(), "http://"+ln.Addr().String()+"/llm/anthropic")
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("prewarm did not connect to gateway")
	}
}
