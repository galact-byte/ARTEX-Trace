package agent

// taskScopeOverview exposes the associated company's rules within a fixed
// context budget. Counts and truncation let callers distinguish a preview from
// the complete authorization scope stored in the database.
func (t *ToolSet) taskScopeOverview() (map[string]any, error) {
	rows, err := t.as.ListTaskScope(t.taskID)
	if err != nil {
		return nil, err
	}
	budget := &overviewTextBudget{remaining: 12000}
	scope := make([]map[string]any, 0)
	for i, row := range rows {
		if i == 32 {
			budget.truncated = true
			break
		}
		entry := map[string]any{"kind": row.Kind, "source": budget.take(row.Source, 300)}
		switch {
		case row.Domain != "":
			entry["value"] = budget.take(row.Domain, 400)
		case row.Net != "":
			entry["value"] = row.Net
		case row.Value != "":
			entry["value"] = budget.take(row.Value, 400)
		}
		if row.CompanyID != nil {
			entry["company_id"] = *row.CompanyID
			if t.cs != nil {
				if company, err := t.cs.GetCompany(*row.CompanyID); err == nil && company != nil {
					entry["company_name"] = budget.take(company.Name, 200)
				}
				if rules, err := t.cs.GetScope(*row.CompanyID); err == nil {
					entry["company_scope_count"] = len(rules)
					companyScope := make([]map[string]any, 0)
					keywords := make([]string, 0)
					for j, rule := range rules {
						if j == 20 {
							budget.truncated = true
							break
						}
						value := rule.Raw
						if value == "" {
							value = rule.Value
						}
						if value == "" {
							value = rule.Domain
						}
						if value == "" {
							value = rule.Net
						}
						companyScope = append(companyScope, map[string]any{"kind": rule.Kind, "value": budget.take(value, 400)})
						if rule.Kind == "keyword" {
							keywords = append(keywords, budget.take(value, 400))
						}
					}
					entry["company_scope"] = companyScope
					entry["company_keywords"] = keywords
				}
			}
		}
		scope = append(scope, entry)
	}
	return map[string]any{"scope": scope, "scope_count": len(rows), "scope_truncated": budget.truncated}, nil
}
