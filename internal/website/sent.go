package website

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Sent remembers what this program last put on the website for a week, so the
// week view can show it without asking the website.
type Sent struct {
	Week        string    `gorm:"primaryKey"`
	SiteID      int       `gorm:"not null"`
	Version     int       `gorm:"not null"`
	Status      string    `gorm:"not null"`
	Fingerprint string    `gorm:"not null"`
	SentAt      time.Time `gorm:"not null"`
}

func (Sent) TableName() string {
	return "website_sent"
}

func FindSent(db *gorm.DB, week string) (Sent, bool, error) {
	var sent Sent
	result := db.Where("week = ?", week).Limit(1).Find(&sent)
	if result.Error != nil {
		return Sent{}, false, result.Error
	}

	return sent, result.RowsAffected > 0, nil
}

func SaveSent(db *gorm.DB, sent Sent) error {
	return db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&sent).Error
}

func ForgetSent(db *gorm.DB, week string) error {
	return db.Where("week = ?", week).Delete(&Sent{}).Error
}
