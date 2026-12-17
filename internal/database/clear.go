package database

import (
	"gorm.io/gorm"

	"go-parafia/internal/calendar"
	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
	"go-parafia/internal/trash"
	"go-parafia/internal/website"
)

type Cleared struct {
	Intentions int64
	Series     int64
	Deceased   int64
	Feasts     int64
}

// ClearRecords deletes the parish records and keeps the settings, the Mass
// schedules and their fixed intentions.
func ClearRecords(db *gorm.DB) (Cleared, error) {
	var cleared Cleared
	err := db.Transaction(func(tx *gorm.DB) error {
		all := tx.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true})

		result := all.Delete(&intentions.Intention{})
		if result.Error != nil {
			return result.Error
		}
		cleared.Intentions = result.RowsAffected

		result = all.Delete(&gregorian.Series{})
		if result.Error != nil {
			return result.Error
		}
		cleared.Series = result.RowsAffected

		err := all.Delete(&funeral.Order{}).Error
		if err != nil {
			return err
		}
		result = all.Delete(&funeral.Deceased{})
		if result.Error != nil {
			return result.Error
		}
		cleared.Deceased = result.RowsAffected

		result = all.Delete(&calendar.Day{})
		if result.Error != nil {
			return result.Error
		}
		cleared.Feasts = result.RowsAffected

		for _, model := range []any{&calendar.FeastImport{}, &trash.Entry{}, &website.Sent{}} {
			err = all.Delete(model).Error
			if err != nil {
				return err
			}
		}

		return masses.ClearLoaded(tx)
	})

	return cleared, err
}

func HasRecords(db *gorm.DB) (bool, error) {
	for _, model := range []any{&intentions.Intention{}, &gregorian.Series{}, &funeral.Deceased{}} {
		var count int64
		err := db.Model(model).Limit(1).Count(&count).Error
		if err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}

	return false, nil
}
