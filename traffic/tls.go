package traffic

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
)

// OpenWithUpstreamCA adds an explicitly authorized PEM CA bundle to this
// recording proxy's system roots. It does not change OS trust or the MITM CA.
// Hostname, validity and chain checks remain enabled; invalid bundles fail closed.
func OpenWithUpstreamCA(dir, addr string, caPEM []byte) (*Traffic, error) {
	if len(bytes.TrimSpace(caPEM)) == 0 || len(caPEM) > 1024*1024 {
		return nil, fmt.Errorf("上游 CA PEM 不能为空或超过 1 MiB")
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("读取系统信任根失败: %w", err)
	}
	for remaining := bytes.TrimSpace(caPEM); len(remaining) > 0; {
		if !bytes.HasPrefix(remaining, []byte("-----BEGIN CERTIFICATE-----")) {
			return nil, fmt.Errorf("上游 CA PEM 包含非证书内容")
		}
		block, rest := pem.Decode(remaining)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return nil, fmt.Errorf("上游 CA PEM 格式无效")
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析上游 CA 失败: %w", err)
		}
		if !certificate.IsCA || !certificate.BasicConstraintsValid || certificate.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, fmt.Errorf("上游信任文件必须包含 CA 证书，而非终端证书或私钥")
		}
		roots.AddCert(certificate)
		remaining = bytes.TrimSpace(rest)
	}
	return openWithUpstreamRoots(dir, addr, roots)
}
