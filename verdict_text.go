package main

import "strings"

func (display textDisplay) renderVerdict(verdict *runVerdict) string {
	if verdict == nil {
		return ""
	}
	width := display.width
	if display.panels {
		width -= 4
	}
	var lines []reportLine
	add := func(text, tone string) {
		for _, row := range wrapCells(text, width) {
			lines = append(lines, reportLine{{text: row, tone: tone}})
		}
	}
	add("Итог полного прогона", ansiAccent)
	if verdict.Overall == "" {
		add("Общая оценка · недостаточно данных", ansiPartial)
	} else {
		lines = append(lines, reportLine{{text: "Общая оценка  ", tone: ansiTitle}, gradeSpan(verdict.Overall)})
		formula := strings.NewReplacer(
			"mean(", "среднее(",
			"capped at ", "предел ",
			"(worst+2)", "(две ступени над минимальной)",
			"A+ needs all A+", "A+ при всех A+",
		).Replace(verdict.Formula)
		add("Расчёт tested-cli · "+formula, "")
		var lower []string
		for _, section := range verdict.Sections {
			if section.Grade > gradeA {
				lower = append(lower, section.Name+" "+string(section.Grade))
			}
		}
		if len(lower) > 0 {
			add("Снизили среднее · "+strings.Join(lower, " · "), "")
		}
	}
	for _, section := range verdict.Sections {
		lines = append(lines, nil, reportLine{{text: section.Name + "  ", tone: ansiTitle}, gradeSpan(section.Grade)})
		if len(section.Limiting) > 0 {
			add("Определили оценку · "+strings.Join(section.Limiting, " · "), "")
		}
		for _, check := range section.Checks {
			text := check.Name + " · " + check.Value
			if check.Reason != "" {
				text += " · " + check.Reason
			}
			for index, row := range wrapCells(text, max(1, width-3)) {
				if index == 0 {
					lines = append(lines, reportLine{gradeSpan(check.Grade), {text: "  " + row}})
				} else {
					lines = append(lines, reportLine{{text: "   " + row}})
				}
			}
		}
	}
	if display.panels {
		return "\n" + strings.Join(display.frame(lines, display.width), "\n") + "\n"
	}
	var text strings.Builder
	text.WriteByte('\n')
	for _, line := range lines {
		text.WriteString(display.drawLine(line) + "\n")
	}
	return text.String()
}

func gradeSpan(value grade) reportSpan {
	switch value {
	case gradeA:
		return reportSpan{string(value), ansiSuccess}
	case gradeB:
		return reportSpan{string(value), ansiAccent}
	case gradeC:
		return reportSpan{string(value), ansiPartial}
	case gradeD:
		return reportSpan{string(value), ansiError}
	default:
		return reportSpan{"—", ""}
	}
}
