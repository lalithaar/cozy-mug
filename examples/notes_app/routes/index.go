//go:build cozygen

// Package routes is generator input for cozy's file-route scanner (ADR 0024):
// route files are parsed, not compiled as-is. The cozygen tag keeps this target
// description out of normal builds until the generated adapters land.
package routes

// HomeView is the notes index view model (target DX). It will embed
// core.Globals so templates can build URLs and render the CSRF field.
type HomeView struct {
	Notes []Note
	Flash string
}

// Get renders the notes index.
//
//cozy:view home
func Get() HomeView {
	return HomeView{}
}
