package gregorian

import (
	"gorm.io/gorm"

	"go-parafia/internal/intentions"
)

func Begin(tx *gorm.DB, first *intentions.Intention) error {
	series, err := Create(tx, first.Content, first.IsOutsideParish)
	if err != nil {
		return err
	}

	first.SeriesID = series.ID
	first.IsGregorian = true
	err = intentions.Save(tx, first)
	if err != nil {
		return err
	}

	return Normalize(tx, series.ID)
}
