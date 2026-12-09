package filingaudit

// BenchmarkTypeStat 保存某一结论类型的标注召回和精确率。
type BenchmarkTypeStat struct {
	Expected, Matched, Actual, Correct int
	Recall, Precision                  float64
}

// BenchmarkReport 保存人工标注结论与本次结论的对照结果。
type BenchmarkReport struct {
	Expected, Actual, Matched, Correct int
	Recall, Precision                  float64
	ByType                             map[string]BenchmarkTypeStat
	Missing                            []AuditConclusion
	FalsePositive                      []AuditConclusion
}

// EvaluateConclusionBenchmark 用途 用人工标注结论计算绝对召回率、精确率和漏报/误报明细。
// 参数 expected 为人工标注，actual 为本次统一结论。
// 返回值 总体与分类型指标，以及未召回和误报结论。
func EvaluateConclusionBenchmark(expected, actual []AuditConclusion) BenchmarkReport {
	used := make([]bool, len(actual))
	report := BenchmarkReport{Expected: len(expected), Actual: len(actual),
		ByType: make(map[string]BenchmarkTypeStat)}
	for _, want := range expected {
		match := -1
		best := 0
		for index, got := range actual {
			if used[index] || got.Conclusion != want.Conclusion {
				continue
			}
			score := auditConclusionMatchScore(want, got)
			if score > best {
				best, match = score, index
			}
		}
		stat := report.ByType[want.Conclusion]
		stat.Expected++
		if match >= 0 {
			used[match] = true
			report.Matched++
			stat.Matched++
		} else {
			report.Missing = append(report.Missing, want)
		}
		report.ByType[want.Conclusion] = stat
	}
	for index, got := range actual {
		stat := report.ByType[got.Conclusion]
		stat.Actual++
		if used[index] {
			stat.Correct++
			report.Correct++
		} else {
			report.FalsePositive = append(report.FalsePositive, got)
		}
		report.ByType[got.Conclusion] = stat
	}
	report.Recall = benchmarkRate(report.Matched, report.Expected)
	report.Precision = benchmarkRate(report.Correct, report.Actual)
	for kind, stat := range report.ByType {
		stat.Recall = benchmarkRate(stat.Matched, stat.Expected)
		stat.Precision = benchmarkRate(stat.Correct, stat.Actual)
		report.ByType[kind] = stat
	}
	return report
}

func benchmarkRate(part, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(part) / float64(total)
}
