// entries_dossierfile.go implements dossierFileEntry, the Constructor for the "DossierFile" registry row:
// the row that makes the run's board entry a dossier holding the writer's report.

package shedrecipe

import (
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// dossierFileEntry is the Constructor for the "DossierFile" registry row.
// It takes no Config key and returns the DossierFile producer over Env.DossierFile.
// The path of Env.DossierFile must be absolute and every seam non-nil.
func dossierFileEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	const entry = "DossierFile"
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}

	deps := env.DossierFile
	if err := requireAbsRoot(entry, "DossierFile.ReportPath", deps.ReportPath); err != nil {
		return nil, err
	}
	if err := requireSeam(entry, "DossierFile.ChangedPaths", deps.ChangedPaths); err != nil {
		return nil, err
	}
	if err := requireSeam(entry, "DossierFile.MakeDossier", deps.MakeDossier); err != nil {
		return nil, err
	}

	return loomshed.NewDossierFile(row.Name, deps), nil
}
