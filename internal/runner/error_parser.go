package runner

import (
	"fmt"
	"regexp"
	"strings"
)

type errorPattern struct {
	re    *regexp.Regexp
	label string
}

var comsolErrorPatterns = []errorPattern{
	{regexp.MustCompile(`(?i)out of memory|insufficient memory|java\.lang\.OutOfMemoryError|内存不足`), "内存不足（Out of Memory）"},
	{regexp.MustCompile(`(?i)failed to find a solution|did not converge|maximum number of .* iterations reached|last time step is not converged|repeated error test failures|nonlinear solver did not converge|未能找到.*解|未收敛|达到最大.*迭代`), "求解器未收敛（Non-convergence）"},
	{regexp.MustCompile(`(?i)singular matrix|zero pivot|ill-conditioned|奇异矩阵|零主元`), "奇异矩阵 / 边界条件约束不足（Singular Matrix）"},
	{regexp.MustCompile(`(?i)undefined value found|nan or inf|division by zero|未定义值|除以零`), "出现未定义数值或 NaN/Inf"},
	{regexp.MustCompile(`(?i)could not obtain license|license error|license manager|flexnet|无法获取.*许可|许可证`), "COMSOL 授权许可错误"},
	{regexp.MustCompile(`(?i)no space left on device|disk full|not enough space on the disk|磁盘空间不足`), "工作站磁盘空间不足"},
	{regexp.MustCompile(`(?i)file version.*newer|cannot open.*version|版本过高|更高版本`), "模型版本高于工作站 COMSOL 版本"},
	{regexp.MustCompile(`(?i)模型文件已损坏|corrupt|invalid.*model|not a valid`), "模型文件损坏或格式无效"},
	{regexp.MustCompile(`(?i)inverted mesh element|mesh generation failed|反转网格单元|网格剖分失败`), "网格质量异常 / 单元反转"},
}

var errorBannerRe = regexp.MustCompile(`/\*{3,}\s*(错误|Error)\s*\*{3,}/`)

// ExtractErrorSummary scans COMSOL solve.log and stderr.log (both Chinese and English) to produce a concise diagnostic summary.
func ExtractErrorSummary(solveLog, stderrLog string, exitCode int) string {
	combined := solveLog + "\n" + stderrLog
	lines := strings.Split(strings.ReplaceAll(combined, "\r\n", "\n"), "\n")

	// 1. Identify high-level Chinese diagnostic category
	var detectedLabels []string
	seenLabel := map[string]bool{}
	for _, pat := range comsolErrorPatterns {
		if pat.re.MatchString(combined) && !seenLabel[pat.label] {
			seenLabel[pat.label] = true
			detectedLabels = append(detectedLabels, pat.label)
		}
	}

	// 2. Collect explicit COMSOL Error/Exception lines (including lines right after /*****错误********/)
	var keyLines []string
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if errorBannerRe.MatchString(line) {
			// Grab meaningful lines immediately after COMSOL's /*****错误********/ block
			for j := i + 1; j < len(lines) && j <= i+8; j++ {
				next := strings.TrimSpace(lines[j])
				if next == "" || strings.HasPrefix(next, "/***") || strings.HasPrefix(next, "<<<") || strings.HasPrefix(next, "===") {
					continue
				}
				if strings.HasPrefix(next, "总时间:") || strings.HasPrefix(next, "Total time:") {
					break
				}
				keyLines = append(keyLines, next)
			}
			continue
		}

		low := strings.ToLower(line)
		isErrLine := strings.HasPrefix(low, "error:") ||
			strings.HasPrefix(low, "severe:") ||
			strings.HasPrefix(low, "exception") ||
			strings.Contains(low, "exception:") ||
			strings.Contains(low, "failed to find a solution") ||
			strings.Contains(low, "did not converge") ||
			strings.Contains(low, "not converged") ||
			strings.Contains(low, "out of memory") ||
			strings.Contains(low, "singular matrix") ||
			strings.Contains(low, "undefined value") ||
			strings.Contains(low, "could not obtain license") ||
			strings.Contains(low, "time step is not converged") ||
			strings.Contains(line, "未能找到") ||
			strings.Contains(line, "未收敛") ||
			strings.Contains(line, "奇异矩阵") ||
			strings.Contains(line, "内存不足")

		if isErrLine {
			keyLines = append(keyLines, line)
			for j := i + 1; j < len(lines) && j <= i+3; j++ {
				next := strings.TrimSpace(lines[j])
				if strings.HasPrefix(next, "-") || strings.HasPrefix(next, "Detail") || strings.HasPrefix(next, "Feature") || strings.HasPrefix(next, "特征:") {
					keyLines = append(keyLines, "  "+next)
				} else {
					break
				}
			}
		}
	}

	var sb strings.Builder
	if len(detectedLabels) > 0 {
		sb.WriteString("可能原因：")
		sb.WriteString(strings.Join(detectedLabels, "；"))
		sb.WriteString("\n")
	} else if exitCode != 0 {
		sb.WriteString(fmt.Sprintf("求解进程以非零状态码退出（ExitCode: %d）\n", exitCode))
	}

	if len(keyLines) > 0 {
		dedup := uniqueKeepOrder(keyLines)
		if len(dedup) > 12 {
			dedup = dedup[len(dedup)-12:]
		}
		sb.WriteString("关键报错：\n")
		for _, l := range dedup {
			sb.WriteString("• ")
			sb.WriteString(l)
			sb.WriteString("\n")
		}
	} else {
		var tail []string
		for i := len(lines) - 1; i >= 0 && len(tail) < 8; i-- {
			l := strings.TrimSpace(lines[i])
			if l != "" {
				tail = append([]string{l}, tail...)
			}
		}
		if len(tail) > 0 {
			sb.WriteString("日志末尾摘要：\n")
			sb.WriteString(strings.Join(tail, "\n"))
		} else {
			sb.WriteString("未获取到详细报错日志，请点击“实时日志”查看完整记录。")
		}
	}

	return strings.TrimSpace(sb.String())
}

func uniqueKeepOrder(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
