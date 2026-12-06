package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type reportChart struct {
	title   string
	values  []chartDatum
	scale   float64
	stacked bool
}

type chartDatum struct {
	label   string
	value   string
	measure float64
	tone    string
}

type chartColor struct{ trueColor, color256, basic string }

var chartRamp = [...]string{"lavender", "indigo", "azure", "teal", "mint"}

var chartColors = map[string]chartColor{
	"lavender": {"\x1b[38;2;187;155;247m", "\x1b[38;5;183m", ansiWait},
	"indigo":   {"\x1b[38;2;155;170;252m", "\x1b[38;5;147m", ansiWait},
	"azure":    {"\x1b[38;2;111;192;244m", "\x1b[38;5;75m", ansiMeasure},
	"teal":     {"\x1b[38;2;100;218;220m", "\x1b[38;5;80m", ansiMeasure},
	"mint":     {"\x1b[38;2;116;230;192m", "\x1b[38;5;85m", ansiMeasure},
}

func (chart reportChart) lines(width int) []reportLine {
	var lines []reportLine
	for _, title := range wrapCells(chart.title, width) {
		lines = append(lines, reportLine{{text: title, tone: ansiTitle}})
	}
	if chart.stacked {
		return append(lines, chart.phaseLines(width)...)
	}

	scale := chart.scale
	labels, values := 0, 0
	for _, datum := range chart.values {
		labels, values = max(labels, cellWidth(datum.label)), max(values, cellWidth(datum.value))
		if chart.scale == 0 {
			scale = max(scale, datum.measure)
		}
	}
	length := min(28, width-labels-values-4)
	for _, datum := range chart.values {
		label := padCells(datum.label, labels)
		value := strings.Repeat(" ", values-cellWidth(datum.value)) + datum.value
		if length < 8 {
			for _, text := range wrapCells(datum.label+"  "+datum.value, width) {
				lines = append(lines, reportLine{{text: text, tone: datum.tone}})
			}
			lines = append(lines, meter(datum.measure, scale, min(width, 28), datum.tone))
			continue
		}
		line := reportLine{{text: label + "  "}}
		line = append(line, meter(datum.measure, scale, length, datum.tone)...)
		line = append(line, reportSpan{text: "  "}, reportSpan{text: value, tone: datum.tone})
		lines = append(lines, line)
	}
	return lines
}

func meter(value, scale float64, length int, tone string) reportLine {
	if length <= 0 {
		return nil
	}
	filled := 0
	if scale > 0 {
		filled = int(math.Round(min(1, max(0, value/scale)) * float64(length*8)))
	}
	whole, fraction := filled/8, filled%8
	var line reportLine
	for i := 0; i < whole; i++ {
		color := chartRamp[i*len(chartRamp)/length]
		if n := len(line); n > 0 && line[n-1].tone == color {
			line[n-1].text += "▰"
		} else {
			line = append(line, reportSpan{text: "▰", tone: color})
		}
	}
	if fraction > 0 {
		line = append(line, reportSpan{text: string(fractionalBlock[fraction]), tone: tone})
		whole++
	}
	return append(line, reportSpan{text: strings.Repeat("─", length-whole), tone: ansiBorder})
}

var fractionalBlock = [...]rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉'}

func (chart reportChart) phaseLines(width int) []reportLine {
	// Network phases share one scale: measured time to headers + measured transfer time.
	wait, transfer := chart.values[0], chart.values[1]
	total := wait.measure + transfer.measure
	var lines []reportLine
	if total > 0 {
		length := min(width, 40)
		waitCells := int(math.Round(wait.measure / total * float64(length)))
		lines = append(lines, reportLine{
			{text: strings.Repeat("▱", waitCells), tone: wait.tone},
			{text: strings.Repeat("▰", length-waitCells), tone: transfer.tone},
		})
	}
	waitLegend := "▱ " + wait.label + "  " + wait.value
	transferLegend := "▰ " + transfer.label + "  " + transfer.value
	gap := width - cellWidth(waitLegend) - cellWidth(transferLegend)
	if gap >= 3 {
		return append(lines, reportLine{
			{text: waitLegend, tone: wait.tone},
			{text: strings.Repeat(" ", gap)},
			{text: transferLegend, tone: transfer.tone},
		})
	}
	for _, legend := range []reportSpan{{waitLegend, wait.tone}, {transferLegend, transfer.tone}} {
		for _, row := range wrapCells(legend.text, width) {
			lines = append(lines, reportLine{{text: row, tone: legend.tone}})
		}
	}
	return lines
}

func hashTrend(values []float64, width int) []reportLine {
	minimum, maximum := slices.Min(values), slices.Max(values)
	if maximum == 0 {
		return nil
	}
	const title = "В ходе замера · 1 поток"
	heights := [...]rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	var plot reportLine
	for i, value := range values {
		height := 3
		if maximum > minimum {
			height = int(math.Round((value - minimum) / (maximum - minimum) * 7))
		}
		shade := chartRamp[i*len(chartRamp)/len(values)]
		plot = append(plot, reportSpan{text: string(heights[height]), tone: shade})
	}
	legend := fmt.Sprintf("%.0f–%.0f МиБ/с", minimum, maximum)
	if minimum == maximum {
		legend = fmt.Sprintf("%.0f МиБ/с", maximum)
	}
	var lines []reportLine
	for _, text := range wrapCells(title, width) {
		lines = append(lines, reportLine{{text: text, tone: ansiTitle}})
	}
	if plot.width()+2+cellWidth(legend) <= width {
		return append(lines, append(plot, reportSpan{text: "  " + legend}))
	}
	lines = append(lines, plot)
	for _, text := range wrapCells(legend, width) {
		lines = append(lines, reportLine{{text: text}})
	}
	return lines
}
