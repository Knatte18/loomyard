// orchrolereader.go adapts the orch module's hub-wide role render to the reader heddle's orch prompt file takes.

package main

import (
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/orchengine"
)

// orchRoleReader returns the orch role as a reader of the whole hub sees it, with its side files in the role's order.
func orchRoleReader() (heddleengine.OrchRole, error) {
	text, sideFiles, err := orchengine.HubRole()
	if err != nil {
		return heddleengine.OrchRole{}, err
	}
	role := heddleengine.OrchRole{Text: text}
	for _, side := range sideFiles {
		role.SideFiles = append(role.SideFiles, heddleengine.OrchSideFile(side))
	}
	return role, nil
}
