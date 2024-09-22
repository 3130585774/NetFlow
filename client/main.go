// client/main.go
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/exp/rand"
)

const (
	helloMessage      = "hello"        // 初始消息，用于确认客户端 UDP 地址
	serverControlAddr = "你的服务器IP:7000" // 替换为你的服务端控制端口地址
)

// ServiceType 定义服务类型
type ServiceType string

const (
	TCP ServiceType = "tcp"
	UDP ServiceType = "udp"
)

// Service 表示一个转发的服务
type Service struct {
	PublicPort    int          `json:"public_port"`
	Protocol      ServiceType  `json:"protocol"`
	TargetAddr    string       `json:"target_addr"`
	PublicConn    net.Conn     `json:"-"`
	PublicUDPConn *net.UDPConn `json:"-"`
	ServerUDPAddr *net.UDPAddr `json:"-"`
	UDPMutex      sync.Mutex   `json:"-"`
}

func main() {
	// 使用命令行参数指定 ClientID、协议类型和内网服务地址
	clientID := flag.String("id", "client1", "客户端ID")
	protocol := flag.String("protocol", "tcp", "协议类型 (tcp/udp)")
	localAddr := flag.String("local", "127.0.0.1:8080", "内网服务地址")
	flag.Parse()

	// 连接服务端控制端口
	conn, err := net.Dial("tcp", serverControlAddr)
	if err != nil {
		log.Fatalf("连接服务端失败: %v", err)
	}
	defer conn.Close()

	// 发送注册信息: ClientID|protocol|内网地址\n
	registerInfo := fmt.Sprintf("%s|%s|%s\n", *clientID, *protocol, *localAddr)
	_, err = conn.Write([]byte(registerInfo))
	if err != nil {
		log.Fatalf("发送注册信息失败: %v", err)
	}
	log.Printf("已发送注册信息: ClientID=%s, 协议=%s, 内网地址=%s", *clientID, *protocol, *localAddr)

	reader := bufio.NewReader(conn)

	for {
		// 读取服务端的分配信息，格式为: publicPort|protocol\n
		line, err := reader.ReadString('\n')
		if err != nil {
			if err != io.EOF {
				log.Println("读取分配信息失败:", err)
			}
			return
		}
		line = strings.TrimSpace(line)
		parts := strings.Split(line, "|")
		if len(parts) != 2 {
			log.Println("分配信息格式错误")
			continue
		}

		publicPort, err := strconv.Atoi(parts[0])
		if err != nil {
			log.Printf("无效的公网端口: %s", parts[0])
			continue
		}
		reqProtocol := ServiceType(strings.ToLower(parts[1]))

		if reqProtocol != TCP && reqProtocol != UDP {
			log.Printf("未知的协议类型: %s", reqProtocol)
			continue
		}

		service := &Service{
			PublicPort: publicPort,
			Protocol:   reqProtocol,
			TargetAddr: *localAddr,
		}

		// 根据协议类型处理转发
		if reqProtocol == TCP {
			go handleTCPService(conn, service)
		} else if reqProtocol == UDP {
			go handleUDPService(conn, service)
		}
	}
}

// handleTCPService 处理 TCP 流量转发
func handleTCPService(conn net.Conn, service *Service) {
	// 创建与服务端的 TCP 连接
	clientConn, err := net.Dial("tcp", conn.RemoteAddr().String())
	if err != nil {
		log.Printf("连接服务端 TCP 失败: %v", err)
		return
	}
	defer clientConn.Close()

	// 发送转发请求标识，格式为: forward|publicPort|protocol|targetAddr\n
	forwardInfo := fmt.Sprintf("forward|%d|%s|%s\n", service.PublicPort, service.Protocol, service.TargetAddr)
	_, err = clientConn.Write([]byte(forwardInfo))
	if err != nil {
		log.Printf("发送转发请求失败: %v", err)
		return
	}

	// 建立与内网服务的 TCP 连接
	localConn, err := net.Dial("tcp", service.TargetAddr)
	if err != nil {
		log.Printf("连接内网服务 %s 失败: %v", service.TargetAddr, err)
		return
	}
	defer localConn.Close()

	// 双向数据转发
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		_, err := io.Copy(clientConn, localConn)
		if err != nil {
			log.Printf("从内网 TCP 转发到服务端失败: %v", err)
		}
	}()

	go func() {
		defer wg.Done()
		_, err := io.Copy(localConn, clientConn)
		if err != nil {
			log.Printf("从服务端 TCP 转发到内网失败: %v", err)
		}
	}()

	wg.Wait()
}

// handleUDPService 处理 UDP 流量转发
func handleUDPService(conn net.Conn, service *Service) {
	// 创建一个 UDP 连接，用于与服务端通信
	clientUDPConn, err := net.Dial("udp", serverControlAddr)
	if err != nil {
		log.Printf("连接服务端 UDP 失败: %v", err)
		return
	}
	defer clientUDPConn.Close()

	// 发送 "hello" 消息，告知服务端客户端的 UDP 地址
	_, err = clientUDPConn.Write([]byte(helloMessage))
	if err != nil {
		log.Printf("发送 UDP hello 消息失败: %v", err)
		return
	}
	log.Printf("已发送 UDP hello 消息")

	// 创建与内网服务的 UDP 连接
	localUDPConn, err := net.Dial("udp", service.TargetAddr)
	if err != nil {
		log.Printf("连接内网 UDP 服务 %s 失败: %v", service.TargetAddr, err)
		return
	}
	defer localUDPConn.Close()

	// 双向数据转发
	var wg sync.WaitGroup
	wg.Add(2)

	// 从服务端接收 UDP 数据并转发到内网服务
	go func() {
		defer wg.Done()
		buffer := make([]byte, 65535)
		for {
			n, err := clientUDPConn.Read(buffer)
			if err != nil {
				if err != io.EOF {
					log.Printf("读取来自服务端的 UDP 数据失败: %v", err)
				}
				return
			}
			_, err = localUDPConn.Write(buffer[:n])
			if err != nil {
				log.Printf("转发 UDP 数据到内网服务失败: %v", err)
				return
			}
		}
	}()

	// 从内网服务接收 UDP 数据并转发回服务端
	go func() {
		defer wg.Done()
		buffer := make([]byte, 65535)
		for {
			n, err := localUDPConn.Read(buffer)
			if err != nil {
				if err != io.EOF {
					log.Printf("读取内网 UDP 数据失败: %v", err)
				}
				return
			}
			_, err = clientUDPConn.Write(buffer[:n])
			if err != nil {
				log.Printf("转发 UDP 数据到服务端失败: %v", err)
				return
			}
		}
	}()

	wg.Wait()
}

// listServicesHandler 提供一个 HTTP API 展示当前注册的服务
func listServicesHandler(w http.ResponseWriter, r *http.Request) {
	servicesMu.Lock()
	defer servicesMu.Unlock()

	serviceList := make([]*Service, 0, len(services))
	for _, service := range services {
		serviceList = append(serviceList, &Service{
			PublicPort: service.PublicPort,
			TargetAddr: service.TargetAddr,
			ClientID:   service.ClientID,
			Protocol:   service.Protocol,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(serviceList)
}

func main() {
	rand.NewSource(time.Now().UnixNano())

	// 启动控制端口监听
	go func() {
		listener, err := net.Listen("tcp", controlAddr)
		if err != nil {
			log.Fatalf("无法监听控制端口 %s: %v", controlAddr, err)
		}
		defer listener.Close()
		log.Printf("服务端正在监听控制端口 %s", controlAddr)

		for {
			conn, err := listener.Accept()
			if err != nil {
				log.Println("接受控制连接失败:", err)
				continue
			}
			go handleControlConn(conn)
		}
	}()

	// 启动 API 服务器
	http.HandleFunc("/services", listServicesHandler)
	go func() {
		log.Printf("服务端 API 正在监听 %s", apiAddr)
		if err := http.ListenAndServe(apiAddr, nil); err != nil {
			log.Fatalf("API 服务器启动失败: %v", err)
		}
	}()

	// 阻塞主 goroutine
	select {}
}
