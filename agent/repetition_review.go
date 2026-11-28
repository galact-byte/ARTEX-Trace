package agent

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Autumn-27/artex/db"
)

type repeatedDirection struct {
	Summary         string  `json:"summary"`
	IntentIDs       []int64 `json:"intent_ids"`
	EvidenceIDs     []int64 `json:"evidence_ids"`
	ReuseAuthorized bool    `json:"reuse_authorized"`
}

// Identical declared inputs are candidates, not proof of equivalent runtime
// identity or environment. No work is closed and no evidence is trusted here.
func repetitionReview(nodes []*db.Node, parents, yields map[int64][]int64, edgesTruncated bool) map[string]any {
	groups := make(map[string]*repeatedDirection)
	keys := make([]string, 0)
	for _, node := range nodes {
		switch node.State {
		case "open", "running", "done", "blocked", "exhausted":
		default:
			continue
		}
		var payload map[string]any
		decoder := json.NewDecoder(bytes.NewReader(node.Payload))
		decoder.UseNumber()
		if decoder.Decode(&payload) != nil || payload == nil {
			continue
		}
		summary, _ := payload["summary"].(string)
		if strings.TrimSpace(summary) == "" {
			continue
		}
		signature, err := json.Marshal(struct {
			Payload map[string]any
			Parents []int64
		}{payload, sortedUniqueIDs(parents[node.ID])})
		if err != nil {
			continue
		}
		key := string(signature)
		group := groups[key]
		if group == nil {
			group = &repeatedDirection{Summary: summary, EvidenceIDs: []int64{}}
			groups[key] = group
			keys = append(keys, key)
		}
		group.IntentIDs = append(group.IntentIDs, node.ID)
		group.EvidenceIDs = append(group.EvidenceIDs, yields[node.ID]...)
	}
	candidates := make([]*repeatedDirection, 0)
	for _, key := range keys {
		group := groups[key]
		if len(group.IntentIDs) < 2 {
			continue
		}
		group.IntentIDs = sortedUniqueIDs(group.IntentIDs)
		group.EvidenceIDs = sortedUniqueIDs(group.EvidenceIDs)
		candidates = append(candidates, group)
		if len(candidates) == 10 {
			break
		}
	}
	return map[string]any{
		"available": true, "checked_intents": len(nodes), "intent_window_limit": 300, "edge_window_limit": 5000,
		"window_complete": len(nodes) < 300 && !edgesTruncated, "candidate_limit": 10, "candidates": candidates,
		"no_open_or_running_in_window": !slices.ContainsFunc(nodes, func(n *db.Node) bool { return n.State == "open" || n.State == "running" }),
		"note":                         "仅检查窗口内声明输入及前置节点完全相同的重复候选，不代表运行身份或环境相同，也不证明停滞。用 node_detail 回查原始证据及时间，核对目标、身份、参数、环境版本与有效期；缺信息或任一变化须重新验证。没有漏洞不等于没有有效进展。此提示不授权跳过工作、自动复用结论或结束任务。",
	}
}

func sortedUniqueIDs(ids []int64) []int64 {
	result := append([]int64{}, ids...)
	slices.Sort(result)
	return slices.Compact(result)
}
