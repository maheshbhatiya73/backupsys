package utils

import (
	"fmt"
	"strings"
	"time"
)

type Stepper struct {
	maxWidth int
}

func NewStepper() *Stepper {
	return &Stepper{}
}

func (s *Stepper) Run(name string, fn func() error) error {
	if len(name) > s.maxWidth {
		s.maxWidth = len(name)
	}

	prefix := colorBlue("➜  " + padRight(name, s.maxWidth) + " …")
	sp := NewSpinner()
	sp.Start(prefix)
	start := time.Now()

	err := fn()

	sp.StopAndClear()
	elapsed := time.Since(start).Round(time.Millisecond)

	if err != nil {
		fmt.Printf("%s  %s (%s)\n", colorRed("✖"), StepFailMsg(err), elapsed)
		return err
	}

	fmt.Printf("%s  %s (%s)\n", colorGreen("✔"), padRight(name+" done", s.maxWidth+5), elapsed)
	return nil
}

func padRight(s string, width int) string {
	if len(s) < width {
		return s + strings.Repeat(" ", width-len(s))
	}
	return s
}

func colorBlue(s string) string  { return "\x1b[34m" + s + "\x1b[0m" }
func colorGreen(s string) string { return "\x1b[32m" + s + "\x1b[0m" }
func colorRed(s string) string   { return "\x1b[31m" + s + "\x1b[0m" }

func StepFailMsg(err error) string {
	return colorRed("failed") + ": " + err.Error()
}
