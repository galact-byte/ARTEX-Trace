package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var androidProxyHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
var androidProxyLock sync.Mutex
var androidProxyKeys = []string{"http_proxy", "global_http_proxy_host", "global_http_proxy_port", "global_http_proxy_exclusion_list", "global_proxy_pac_url"}

func validateAndroidProxy(address string) error {
	host, port, err := net.SplitHostPort(address)
	n, numberErr := strconv.Atoi(port)
	if err != nil || numberErr != nil || n < 1 || n > 65535 || !androidProxyHost.MatchString(host) {
		return errors.New("proxy_address 必须为有效的 IPv4/主机名:端口（1–65535），不接受凭据、IPv6 或 shell 语法")
	}
	return nil
}

func androidShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

// The lock prevents overlapping workflows from restoring each other's device settings.
func prepareAndroidProxy(ctx context.Context, e *clientEvidence, adb, serial, address string) (func() error, error) {
	if !androidProxyLock.TryLock() {
		return nil, errors.New("另一个临时设备代理工作流尚未恢复，请等待后重试")
	}
	unlock := true
	defer func() {
		if unlock {
			androidProxyLock.Unlock()
		}
	}()
	command := func(c context.Context, stem string, args ...string) ([]byte, error) {
		return e.command(c, adb, stem, append([]string{"-s", serial}, args...)...)
	}
	read := func(c context.Context, stem string) (map[string]string, error) {
		state := map[string]string{}
		for i, key := range androidProxyKeys {
			raw, err := command(c, fmt.Sprintf("%s-%02d", stem, i), "shell", "settings", "get", "global", key)
			if err != nil {
				return nil, err
			}
			value := strings.TrimSpace(string(raw))
			if strings.ContainsAny(value, "\x00\r\n") || strings.Contains(value, "Exception") {
				return nil, errors.New("无法可靠读取设备代理状态")
			}
			if value != "null" {
				state[key] = value
			}
		}
		return state, nil
	}
	before, err := read(ctx, "proxy-before")
	if err != nil {
		return nil, err
	}
	e.report["proxy_before"] = before
	if before["global_proxy_pac_url"] != "" {
		return nil, errors.New("设备已有 PAC 代理；拒绝自动覆盖，需单独适配恢复路径")
	}
	previous := before["http_proxy"]
	if previous == "" || previous == ":0" {
		if before["global_http_proxy_host"] != "" {
			previous = before["global_http_proxy_host"] + ":" + before["global_http_proxy_port"]
			if err := validateAndroidProxy(previous); err != nil {
				return nil, errors.New("已有代理状态无法可靠恢复，拒绝更改")
			}
		} else {
			previous = ":0"
		}
	}
	host, port, _ := net.SplitHostPort(address)
	reverse := host == "127.0.0.1" || host == "localhost"
	endpoint := "tcp:" + port
	if reverse {
		raw, err := command(ctx, "proxy-reverse-before", "reverse", "--list")
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 3 && fields[len(fields)-2] == endpoint {
				return nil, errors.New("设备端口已有 ADB reverse 映射，拒绝覆盖")
			}
		}
	}
	removeReverse, uncertainReverse := false, false
	unlock = false
	cleanup := func() error {
		defer androidProxyLock.Unlock()
		// Cancellation of a workflow must not cancel its rollback.
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var restoreErr error
		_, err := command(c, "proxy-restore-effective", "shell", "settings", "put", "global", "http_proxy", androidShellQuote(previous))
		restoreErr = errors.Join(restoreErr, err)
		for i, key := range androidProxyKeys {
			args := []string{"shell", "settings", "delete", "global", key}
			if value, exists := before[key]; exists {
				args = []string{"shell", "settings", "put", "global", key, androidShellQuote(value)}
			}
			_, err = command(c, fmt.Sprintf("proxy-restore-%02d", i), args...)
			restoreErr = errors.Join(restoreErr, err)
		}
		after, err := read(c, "proxy-after")
		restoreErr = errors.Join(restoreErr, err)
		if err == nil && !reflect.DeepEqual(before, after) {
			restoreErr = errors.Join(restoreErr, errors.New("设备代理未恢复到原状态，请依据 proxy_before 手动恢复"))
		}
		e.report["proxy_after"] = after
		if uncertainReverse {
			raw, err := command(c, "proxy-reverse-recheck", "reverse", "--list")
			restoreErr = errors.Join(restoreErr, err)
			if err == nil {
				for _, line := range strings.Split(string(raw), "\n") {
					fields := strings.Fields(line)
					if len(fields) < 3 || fields[len(fields)-2] != endpoint {
						continue
					}
					if fields[len(fields)-1] == endpoint {
						removeReverse = true
					} else {
						removeReverse = false
						restoreErr = errors.Join(restoreErr, errors.New("取消后发现目标不同的 ADB reverse 映射，拒绝自动删除"))
						break
					}
				}
			}
		}
		if removeReverse {
			_, err = command(c, "proxy-reverse-remove", "reverse", "--remove", endpoint)
			restoreErr = errors.Join(restoreErr, err)
		}
		e.report["proxy_restored"] = restoreErr == nil
		if restoreErr != nil {
			e.report["proxy_restore_error"] = restoreErr.Error()
		}
		return restoreErr
	}
	e.report["proxy_address"] = address
	e.report["proxy_restored"] = false
	e.report["proxy_change_approved"] = true
	e.report["limitations"] = []string{"代理仅在明确批准的工作流中临时设置，结束后核对恢复；未更改证书、提权或绕过证书绑定。", "代理设置成功不证明目标应用使用代理；实际请求需从抓包记录独立关联。identity 不证明登录身份，未采集到的连接不视为已覆盖。"}
	if reverse {
		if _, err := command(ctx, "proxy-reverse-create", "reverse", "--no-rebind", endpoint, endpoint); err != nil {
			// Cancellation can race with a successful device-side mutation.
			uncertainReverse = ctx.Err() != nil
			return cleanup, err
		}
		removeReverse = true
	}
	if _, err = command(ctx, "proxy-set", "shell", "settings", "put", "global", "http_proxy", address); err != nil {
		return cleanup, err
	}
	raw, err := command(ctx, "proxy-check", "shell", "settings", "get", "global", "http_proxy")
	if err == nil && strings.TrimSpace(string(raw)) != address {
		err = errors.New("设备未接受代理设置，不能按命令退出码假报成功")
	}
	return cleanup, err
}
