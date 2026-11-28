// Package taskbudget exposes task-scoped stop causes without coupling model
// routing to PostgreSQL implementation details.
package taskbudget

import "errors"

var Exceeded = errors.New("任务 Token 预算不足，请核对消耗或提高预算后恢复")
