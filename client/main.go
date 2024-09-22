package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"sync"

	"github.com/xtaci/smux"
)

const (
	serverControlAddr = "127.0.0.1:7200" // 替换为你的服务端控制端口地址
)

func handleForward(localConn net.Conn, stream *smux.Stream) {
	defer localConn.Close()
	defer stream.Close()

	var wg sync.WaitGroup
	wg.Add(2)

	// 从本地服务转发到服务端
	go func() {
		defer wg.Done()
		_, err := io.Copy(stream, localConn)
		if err != nil {
			log.Println("从本地转发到服务端失败:", err)
		}
	}()

	// 从服务端转发到本地服务
	go func() {
		defer wg.Done()
		_, err := io.Copy(localConn, stream)
		if err != nil {
			log.Println("从服务端转发到本地失败:", err)
		}
	}()

	wg.Wait()
}

func main() {
	// 使用命令行参数指定 ClientID 和内网服务地址
	clientID := flag.String("id", "client1", "客户端ID")
	localAddr := flag.String("local", "127.0.0.1:8000", "内网服务地址")
	flag.Parse()

	// 连接服务端控制端口
	conn, err := net.Dial("tcp", serverControlAddr)
	if err != nil {
		log.Fatalf("连接服务端失败: %v", err)
	}
	defer conn.Close()

	// 建立 smux 会话
	session, err := smux.Client(conn, nil)
	if err != nil {
		log.Fatalf("创建 smux 会话失败: %v", err)
	}
	defer session.Close()

	// 打开一个 smux 流，用于发送注册信息
	stream, err := session.OpenStream()
	if err != nil {
		log.Fatalf("打开 smux 流失败: %v", err)
	}

	// 发送注册信息: ClientID 内网地址
	registerInfo := fmt.Sprintf("%s %s\n", *clientID, *localAddr)
	_, err = stream.Write([]byte(registerInfo))
	if err != nil {
		log.Fatalf("发送注册信息失败: %v", err)
	}
	log.Printf("已发送注册信息: ClientID=%s, 内网地址=%s", *clientID, *localAddr)

	// 维持一个 goroutine 以保持会话活跃
	go func() {
		buf := make([]byte, 1)
		for {
			_, err := stream.Read(buf)
			if err != nil {
				if err != io.EOF {
					log.Println("读取数据失败:", err)
				}
				break
			}
		}
	}()

	// 监听来自服务端的新流
	for {
		newStream, err := session.AcceptStream()
		if err != nil {
			log.Println("接受新流失败:", err)
			break
		}

		// 连接到本地服务
		localConn, err := net.Dial("tcp", *localAddr)
		if err != nil {
			log.Printf("连接本地服务 %s 失败: %v", *localAddr, err)
			newStream.Close()
			continue
		}

		log.Printf("开始转发公网连接到本地服务: %s", *localAddr)
		go handleForward(localConn, newStream)
	}

	log.Println("服务端连接关闭")
}
