// Package clientip 解析可信代理链上的真实客户端 IP。
//
// 规则：
//  1. 直连（对端不在可信代理白名单里）：只信 RemoteAddr，忽略一切转发头；
//  2. 对端可信：从 X-Forwarded-For 最右往左找第一个不可信的地址；
//  3. 整条链都可信：取最左（最初的客户端）；
//  4. 头里出现非法地址：整条头不可信，回退 RemoteAddr；
//  5. 没有 XFF 时才看 X-Real-IP，且同样要求对端可信。
//
// 之所以要自己解析：当前依赖的 Gin 版本（v1.3.0）没有 SetTrustedProxies，
// 它的 ClientIP 会无条件取 X-Forwarded-For 的第一个值，客户端可以随意伪造。
// 我们在入口关闭 Gin 的转发头读取，并把解析结果写回 RemoteAddr，
// 这样业务代码里的 c.ClientIP() 不需要改动。
package clientip

import (
	"fmt"
	"net"
	"strings"

	"github.com/gin-gonic/gin"
)

// ContextKey 是解析结果在 gin.Context 里的键，方便需要原始值时直接取。
const ContextKey = "client_ip"

// Parser 持有可信代理网段；零值表示不信任任何代理。
type Parser struct {
	trusted []*net.IPNet
}

// New 按 CIDR 列表构造 Parser。支持裸 IP（自动补 /32 或 /128）。
func New(cidrs []string) (*Parser, error) {
	parser := &Parser{}
	for _, raw := range cidrs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		cidr := raw
		if !strings.Contains(cidr, "/") {
			ip := net.ParseIP(cidr)
			if ip == nil {
				return nil, fmt.Errorf("invalid trusted proxy %q", raw)
			}
			if ip.To4() != nil {
				cidr += "/32"
			} else {
				cidr += "/128"
			}
		}
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy %q: %w", raw, err)
		}
		parser.trusted = append(parser.trusted, network)
	}
	return parser, nil
}

// FromList 解析逗号分隔的环境变量值。
func FromList(value string) (*Parser, error) {
	return New(strings.Split(value, ","))
}

// Trusted 表示是否配置了可信代理。
func (p *Parser) Trusted() bool {
	return p != nil && len(p.trusted) > 0
}

func (p *Parser) contains(ip net.IP) bool {
	if p == nil {
		return false
	}
	for _, network := range p.trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// Resolve 返回可信的客户端 IP。remoteAddr 形如 "1.2.3.4:5678"，
// xff 是 X-Forwarded-For 的原始值，realIP 是 X-Real-IP。
func (p *Parser) Resolve(remoteAddr, xff, realIP string) string {
	host := strings.TrimSpace(remoteAddr)
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		host = parsedHost
	}
	peer := net.ParseIP(strings.TrimSpace(host))
	if peer == nil {
		return ""
	}
	// 1. 直连或来源不可信：忽略所有转发头。
	if !p.contains(peer) {
		return peer.String()
	}

	if header := strings.TrimSpace(xff); header != "" && header != "-" {
		parts := strings.Split(header, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			ip := net.ParseIP(strings.TrimSpace(parts[i]))
			if ip == nil {
				// 头被污染，整体不可信，退回对端地址。
				return peer.String()
			}
			if !p.contains(ip) {
				return ip.String()
			}
		}
		// 3. 全链可信：取最左。
		if ip := net.ParseIP(strings.TrimSpace(parts[0])); ip != nil {
			return ip.String()
		}
	}

	// 4. 没有可用的 XFF，再看 X-Real-IP。
	if ip := net.ParseIP(strings.TrimSpace(realIP)); ip != nil && !p.contains(ip) {
		return ip.String()
	}
	return peer.String()
}

// Middleware 把解析结果写回 Request.RemoteAddr，并放进 Context。
// 需要配合 gin.Engine.ForwardedByClientIP = false 使用。
func (p *Parser) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := p.Resolve(c.Request.RemoteAddr, c.GetHeader("X-Forwarded-For"), c.GetHeader("X-Real-IP"))
		if ip != "" {
			// Gin v1.3.0 的 ClientIP 用 SplitHostPort 取主机，这里补一个端口。
			c.Request.RemoteAddr = net.JoinHostPort(ip, "0")
			c.Set(ContextKey, ip)
		}
		c.Next()
	}
}
