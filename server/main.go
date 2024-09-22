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

	"github.com/xtaci/smux"
)

const (
	controlAddr           = ":7200" // 控制端口，客户端连接到此端口注册服务
	apiAddr               = ":8080" // 状态查询 API 端口
	minPort               = 10000   // 可分配的最小公网端口
	maxPort               = 20000   // 可分配的最大公网端口
	portAllocationRetries = 100     // 端口分配重试次数
)

// Service represents a registered service
type Service struct {
	PublicPort int          `json:"public_port"`
	TargetAddr string       `json:"target_addr"`
	ClientID   string       `json:"client_id"`
	Stream     *smux.Stream `json:"-"`
}

var (
	services    = make(map[int]*Service) // 公网端口到服务的映射
	servicesMu  sync.Mutex
	usedPorts   = make(map[int]bool) // 已使用的端口
	usedPortsMu sync.Mutex
)

func allocatePort() (int, error) {
	for i := 0; i < portAllocationRetries; i++ {
		port := rand.Intn(maxPort-minPort+1) + minPort
		usedPortsMu.Lock()
		if !usedPorts[port] {
			usedPorts[port] = true
			usedPortsMu.Unlock()
			return port, nil
		}
		usedPortsMu.Unlock()
	}
	return 0, fmt.Errorf("无法分配端口")
}

func releasePort(port int) {
	usedPortsMu.Lock()
	delete(usedPorts, port)
	usedPortsMu.Unlock()
}

func handleControlConn(conn net.Conn) {
	defer conn.Close()
	// 建立 smux 会话
	session, err := smux.Server(conn, nil)
	if err != nil {
		log.Println("创建 smux 会话失败:", err)
		return
	}
	defer session.Close()

	// 接收注册信息，格式为: ClientID 内网地址
	stream, err := session.AcceptStream()
	if err != nil {
		log.Println("接受 smux 流失败:", err)
		return
	}
	defer stream.Close()

	line, err := bufio.NewReader(stream).ReadString('\n')
	if err != nil {
		log.Println("读取注册信息失败:", err)
		return
	}
	line = strings.TrimSpace(line)
	parts := strings.Split(line, " ")
	if len(parts) != 2 {
		log.Println("注册信息格式错误")
		return
	}

	clientID := parts[0]
	targetAddr := parts[1]

	// 自动分配公网端口
	publicPort, err := allocatePort()
	if err != nil {
		log.Println("分配公网端口失败:", err)
		return
	}

	service := &Service{
		PublicPort: publicPort,
		TargetAddr: targetAddr,
		ClientID:   clientID,
		Stream:     stream,
	}

	// 注册服务
	servicesMu.Lock()
	services[publicPort] = service
	servicesMu.Unlock()

	log.Printf("已注册服务: ClientID=%s, 公网端口=%d -> 内网地址=%s", clientID, publicPort, targetAddr)

	// 启动公网端口监听
	go handlePublicListener(service, session)

	// 维持会话，监控连接状态
	buf := make([]byte, 1)
	for {
		_, err := stream.Read(buf)
		if err != nil {
			if err != io.EOF {
				log.Println("读取客户端数据失败:", err)
			}
			break
		}
	}

	// 客户端断开，移除服务并释放端口
	servicesMu.Lock()
	delete(services, publicPort)
	servicesMu.Unlock()
	releasePort(publicPort)
	log.Printf("服务已移除: 公网端口=%d", publicPort)
}

func handlePublicListener(service *Service, session *smux.Session) {
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", service.PublicPort))
	if err != nil {
		log.Printf("监听公网端口 %d 失败: %v", service.PublicPort, err)
		return
	}
	defer listener.Close()
	log.Printf("正在监听公网端口 %d", service.PublicPort)

	for {
		publicConn, err := listener.Accept()
		if err != nil {
			log.Printf("接受公网连接失败: %v", err)
			return
		}

		go handleForward(publicConn, session)
	}
}

func handleForward(publicConn net.Conn, session *smux.Session) {
	defer publicConn.Close()

	// 打开一个新的 smux 流，用于转发数据

	stream, err := session.OpenStream()
	if err != nil {
		log.Println("打开 smux 流失败:", err)
		return
	}
	defer stream.Close()

	// 双向转发数据
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		_, err := io.Copy(stream, publicConn)
		if err != nil {
			log.Println("从公网转发到客户端失败:", err)
		}
	}()

	go func() {
		defer wg.Done()
		_, err := io.Copy(publicConn, stream)
		if err != nil {
			log.Println("从客户端转发到公网失败:", err)
		}
	}()

	wg.Wait()
}

func listServicesHandler(w http.ResponseWriter, r *http.Request) {
	servicesMu.Lock()
	defer servicesMu.Unlock()

	serviceList := make([]*Service, 0, len(services))
	for _, service := range services {
		serviceList = append(serviceList, &Service{
			PublicPort: service.PublicPort,
			TargetAddr: service.TargetAddr,
			ClientID:   service.ClientID,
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
