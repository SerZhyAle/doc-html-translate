package main

type reportMailResult int

const (
	mailUnavailable reportMailResult = iota
	mailCompleted
	mailCancelled
)
