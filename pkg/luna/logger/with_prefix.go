// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package logger

import (
	"fmt"

	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

type LoggerWithPrefix struct {
	Prefix string
}

func NewLoggerForPackingMode(m luna.PackingMode) *LoggerWithPrefix {
	var prefix string
	switch m {
	case luna.BinPackingMode:
		prefix = "[bp]"
	case luna.BinSelectionMode:
		prefix = "[bs]"
	default:
		panic(fmt.Sprintf("unknown mode: %s", string(m)))
	}
	return &LoggerWithPrefix{Prefix: prefix}
}

func (l *LoggerWithPrefix) Info(args ...interface{}) {
	klog.InfoDepth(1, l.Prefix+fmt.Sprint(args...))
}

func (l *LoggerWithPrefix) Infof(format string, args ...interface{}) {
	klog.InfofDepth(1, l.Prefix+format, args...)
}

func (l *LoggerWithPrefix) Warning(args ...interface{}) {
	klog.WarningDepth(1, l.Prefix+fmt.Sprint(args...))
}

func (l *LoggerWithPrefix) Warningf(format string, args ...interface{}) {
	klog.WarningfDepth(1, l.Prefix+format, args...)
}

func (l *LoggerWithPrefix) Error(err error) {
	klog.ErrorDepth(1, l.Prefix+err.Error())
}

func (l *LoggerWithPrefix) Errorf(format string, args ...interface{}) {
	klog.ErrorfDepth(1, l.Prefix+format, args...)
}

func (l *LoggerWithPrefix) V(level klog.Level) *withLevelLogger {
	return &withLevelLogger{level: level, prefix: l.Prefix}
}

type withLevelLogger struct {
	level  klog.Level
	prefix string
}

func (ll *withLevelLogger) Info(args ...interface{}) {
	klog.V(ll.level).InfoDepth(1, ll.prefix+fmt.Sprint(args...))
}

func (ll *withLevelLogger) Infof(format string, args ...interface{}) {
	klog.V(ll.level).InfofDepth(1, ll.prefix+format, args...)
}
