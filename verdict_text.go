package main

import "strings"

func (display textDisplay) renderVerdict(verdict *runVerdict) string {
	if verdict == nil {
		return ""
	}
	width := display.contentWidth(display.width)
	var lines []reportLine
	add := func(text, tone string) {
		for _, row := range wrapCells(text, width) {
			lines = append(lines, reportLine{{text: row, tone: tone}})
		}
	}
	badge := reportSpan{"Общая оценка · недостаточно данных", ansiPartial}
	if verdict.Overall != "" {
		badge = gradeSpan(verdict.Overall)
		badge.text = "Общая оценка " + badge.text
		var overview []reportSpan
		for i, section := range verdict.Sections {
			if i != 0 {
				overview = append(overview, reportSpan{"    ", ""})
			}
			overview = append(overview, reportSpan{section.Name + " ", ansiTrack}, gradeSpan(section.Grade))
		}
		if line := reportLine(overview); line.width() <= width {
			lines = append(lines, line, nil)
		}
		formula := strings.NewReplacer(
			"mean(", "среднее(",
			"capped at ", "предел ",
			"(worst+2)", "(две ступени над минимальной)",
			"A+ needs all A+", "A+ при всех A+",
		).Replace(verdict.Formula)
		add("Расчёт tested-cli · "+formula, ansiTrack)
		var lower []string
		for _, section := range verdict.Sections {
			if section.Grade > gradeA {
				lower = append(lower, section.Name+" "+string(section.Grade))
			}
		}
		if len(lower) > 0 {
			add("Снизили среднее · "+strings.Join(lower, " · "), ansiPartial)
		}
	}
	for _, section := range verdict.Sections {
		lines = append(lines, nil, reportLine{{text: section.Name + "  ", tone: ansiTitle}, gradeSpan(section.Grade)})
		if len(section.Limiting) > 0 {
			add("Определили оценку · "+strings.Join(section.Limiting, " · "), ansiPartial)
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
	return strings.Join(display.panel(reportSpan{"Итог полного прогона", ansiTitle}, badge, lines, display.width), "\n") + "\n"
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
