// server/main.go
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	controlAddr           = ":7000" // 控制端口，客户端连接到此端口注册服务
	apiAddr               = ":8000" // 状态查询 API 端口
	minTCPPort            = 6000    // 可分配的最小公网 TCP 端口
	maxTCPPort            = 7000    // 可分配的最大公网 TCP 端口
	minUDPPort            = 7001    // 可分配的最小公网 UDP 端口
	maxUDPPort            = 8000    // 可分配的最大公网 UDP 端口
	portAllocationRetries = 100     // 端口分配重试次数
	registrationDelimiter = "|"
	helloMessage          = "hello" // 初始消息，用于确认客户端 UDP 地址
)

// ServiceType 定义服务类型
type ServiceType string

const (
	TCP ServiceType = "tcp"
	UDP ServiceType = "udp"
)

// Service 表示一个注册的服务
type Service struct {
	PublicPort        int          `json:"public_port"`
	TargetAddr        string       `json:"target_addr"`
	ClientID          string       `json:"client_id"`
	Protocol          ServiceType  `json:"protocol"`
	Conn              net.Conn     `json:"-"`
	UDPConn           *net.UDPConn `json:"-"`
	ClientUDPAddr     *net.UDPAddr `json:"-"`
	PublicUserUDPAddr *net.UDPAddr `json:"-"`
	UDPMutex          sync.Mutex   `json:"-"`
}

var (
	services     = make(map[int]*Service) // 公网端口到服务的映射
	servicesMu   sync.Mutex
	usedTCPPorts = make(map[int]bool)
	usedUDPPorts = make(map[int]bool)
	portsMu      sync.Mutex
)

// allocatePort 在指定协议下随机分配一个可用的公网端口
func allocatePort(protocol ServiceType) (int, error) {
	portsMu.Lock()
	defer portsMu.Unlock()
	var minPort, maxPort int
	if protocol == TCP {
		minPort = minTCPPort
		maxPort = maxTCPPort
	} else {
		minPort = minUDPPort
		maxPort = maxUDPPort
	}

	for i := 0; i < portAllocationRetries; i++ {
		port := rand.Intn(maxPort-minPort+1) + minPort
		if protocol == TCP {
			if !usedTCPPorts[port] {
				usedTCPPorts[port] = true
				return port, nil
			}
		} else {
			if !usedUDPPorts[port] {
				usedUDPPorts[port] = true
				return port, nil
			}
		}
	}
	return 0, fmt.Errorf("无法分配端口")
}

// releasePort 释放已使用的公网端口
func releasePort(protocol ServiceType, port int) {
	portsMu.Lock()
	defer portsMu.Unlock()
	if protocol == TCP {
		delete(usedTCPPorts, port)
	} else {
		delete(usedUDPPorts, port)
	}
}

// handleControlConn 处理来自客户端的注册连接
func handleControlConn(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)

	for {
		// 接收注册信息，格式为: ClientID|protocol|内网地址
		line, err := reader.ReadString('\n')
		if err != nil {
			if err != io.EOF {
				log.Println("读取注册信息失败:", err)
			}
			return
		}
		line = strings.TrimSpace(line)
		parts := strings.Split(line, registrationDelimiter)
		if len(parts) != 3 {
			log.Println("注册信息格式错误")
			return
		}

		clientID := parts[0]
		protocol := ServiceType(strings.ToLower(parts[1]))
		targetAddr := parts[2]

		if protocol != TCP && protocol != UDP {
			log.Printf("未知协议类型: %s", protocol)
			return
		}

		// 自动分配公网端口
		publicPort, err := allocatePort(protocol)
		if err != nil {
			log.Println("分配公网端口失败:", err)
			return
		}

		service := &Service{
			PublicPort: publicPort,
			TargetAddr: targetAddr,
			ClientID:   clientID,
			Protocol:   protocol,
			Conn:       conn,
		}

		// 注册服务
		servicesMu.Lock()
		services[publicPort] = service
		servicesMu.Unlock()

		log.Printf("已注册服务: ClientID=%s, 协议=%s, 公网端口=%d -> 内网地址=%s", clientID, protocol, publicPort, targetAddr)

		// 发送分配的公网端口信息给客户端
		// 格式: publicPort|protocol\n
		response := fmt.Sprintf("%d|%s\n", publicPort, protocol)
		_, err = conn.Write([]byte(response))
		if err != nil {
			log.Println("发送分配端口失败:", err)
			// 取消注册
			servicesMu.Lock()
			delete(services, publicPort)
			servicesMu.Unlock()
			releasePort(protocol, publicPort)
			return
		}

		// 根据协议类型启动相应的处理
		if protocol == TCP {
			go handleTCPService(service)
		} else if protocol == UDP {
			go handleUDPService(service)
		}
	}
}

// handleTCPService 处理 TCP 服务的转发
func handleTCPService(service *Service) {
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", service.PublicPort))
	if err != nil {
		log.Printf("监听公网 TCP 端口 %d 失败: %v", service.PublicPort, err)
		return
	}
	defer listener.Close()
	log.Printf("正在监听公网 TCP 端口 %d", service.PublicPort)

	for {
		publicConn, err := listener.Accept()
		if err != nil {
			log.Printf("接受公网 TCP 连接失败: %v", err)
			return
		}

		// 创建与客户端的 TCP 连接
		clientConn, err := net.Dial("tcp", service.Conn.RemoteAddr().String())
		if err != nil {
			log.Printf("连接客户端 %s 失败: %v", service.Conn.RemoteAddr().String(), err)
			publicConn.Close()
			continue
		}

		// 发送转发请求给客户端，格式为: forward|publicPort|protocol|targetAddr\n
		forwardInfo := fmt.Sprintf("forward|%d|%s|%s\n", service.PublicPort, service.Protocol, service.TargetAddr)
		_, err = clientConn.Write([]byte(forwardInfo))
		if err != nil {
			log.Printf("向客户端发送转发请求失败: %v", err)
			publicConn.Close()
			clientConn.Close()
			continue
		}

		// 双向数据转发
		go func() {
			defer publicConn.Close()
			defer clientConn.Close()
			_, err := io.Copy(clientConn, publicConn)
			if err != nil {
				log.Printf("从公网 TCP 转发到客户端失败: %v", err)
			}
		}()

		go func() {
			defer publicConn.Close()
			defer clientConn.Close()
			_, err := io.Copy(publicConn, clientConn)
			if err != nil {
				log.Printf("从客户端 TCP 转发到公网失败: %v", err)
			}
		}()
	}
}

// handleUDPService 处理 UDP 服务的转发
func handleUDPService(service *Service) {
	udpAddr, err := net.ResolveUDPAddr("udp", fmt.Sprintf(":%d", service.PublicPort))
	if err != nil {
		log.Printf("解析公网 UDP 端口 %d 失败: %v", service.PublicPort, err)
		return
	}

	udpConn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		log.Printf("监听公网 UDP 端口 %d 失败: %v", service.PublicPort, err)
		return
	}
	defer udpConn.Close()

	service.UDPConn = udpConn

	log.Printf("正在监听公网 UDP 端口 %d", service.PublicPort)

	buffer := make([]byte, 65535)

	for {
		n, addr, err := udpConn.ReadFromUDP(buffer)
		if err != nil {
			log.Printf("读取公网 UDP 数据失败: %v", err)
			continue
		}

		// 如果客户端 UDP 地址尚未记录，期望接收到 "hello" 消息
		service.UDPMutex.Lock()
		if service.ClientUDPAddr == nil {
			if strings.TrimSpace(string(buffer[:n])) == helloMessage {
				service.ClientUDPAddr = addr
				log.Printf("已记录客户端 UDP 地址: %s", addr.String())
				service.UDPMutex.Unlock()
				continue
			} else {
				log.Printf("未识别的 UDP 初始消息: %s", string(buffer[:n]))
				service.UDPMutex.Unlock()
				continue
			}
		}
		service.UDPMutex.Unlock()

		// 记录公网用户的 UDP 地址（假设每个 UDP 服务只服务一个公网用户）
		service.UDPMutex.Lock()
		if service.PublicUserUDPAddr == nil {
			service.PublicUserUDPAddr = addr
			log.Printf("已记录公网用户 UDP 地址: %s", addr.String())
		}
		service.UDPMutex.Unlock()

		// 转发 UDP 数据包到客户端的 UDP 地址
		if service.ClientUDPAddr != nil {
			_, err = udpConn.WriteToUDP(buffer[:n], service.ClientUDPAddr)
			if err != nil {
				log.Printf("转发 UDP 数据到客户端失败: %v", err)
				continue
			}
		}

		// 启动一个协程监听来自客户端的 UDP 响应
		go handleUDPResponse(service, addr)
	}
}

// handleUDPResponse 处理来自客户端的 UDP 响应并转发给公网用户
func handleUDPResponse(service *Service, publicUserAddr *net.UDPAddr) {
	buffer := make([]byte, 65535)
	n, clientAddr, err := service.UDPConn.ReadFromUDP(buffer)
	if err != nil {
		log.Printf("读取来自客户端的 UDP 响应失败: %v", err)
		return
	}

	// 确保响应来自正确的客户端 UDP 地址
	service.UDPMutex.Lock()
	valid := clientAddr.String() == service.ClientUDPAddr.String()
	service.UDPMutex.Unlock()

	if !valid {
		log.Printf("收到未知来源的 UDP 响应: %s", clientAddr.String())
		return
	}

	// 转发响应数据包回公网用户
	_, err = service.UDPConn.WriteToUDP(buffer[:n], publicUserAddr)
	if err != nil {
		log.Printf("转发 UDP 响应回公网用户失败: %v", err)
		return
	}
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
	rand.Seed(time.Now().UnixNano())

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
