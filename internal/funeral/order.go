package funeral

import (
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"

	"go-parafia/internal/intentions"
)

var ErrOrderTaken = errors.New("order is no longer in the pool")

type Order struct {
	ID         int               `json:"id"`
	DeceasedID int               `json:"deceased_id" gorm:"index;not null"`
	OrderedBy  string            `json:"ordered_by" gorm:"not null;default:''"`
	Amount     intentions.Grosze `json:"amount" gorm:"not null;default:0"`
	AcceptedOn string            `json:"accepted_on" gorm:"not null;default:''"`
	HandedTo   string            `json:"handed_to" gorm:"not null;default:''"`
	HandedOn   string            `json:"handed_on" gorm:"not null;default:''"`
	CreatedAt  time.Time         `json:"created_at"`
	DeletedAt  gorm.DeletedAt    `json:"-" gorm:"index"`
}

func (Order) TableName() string {
	return "funeral_orders"
}

func (o Order) InPool() bool {
	return o.HandedTo == ""
}

func AddOrders(db *gorm.DB, deceasedID int, orders []Order, now time.Time) error {
	if len(orders) == 0 {
		return nil
	}

	return db.Transaction(func(tx *gorm.DB) error {
		_, err := Find(tx, deceasedID)
		if err != nil {
			return err
		}
		for i := range orders {
			orders[i].ID = 0
			orders[i].DeceasedID = deceasedID
			orders[i].HandedTo, orders[i].HandedOn = "", ""
			orders[i].CreatedAt = now.In(intentions.TimeZone)
		}

		return tx.Create(&orders).Error
	})
}

func Orders(db *gorm.DB, deceasedID int) ([]Order, error) {
	var list []Order
	err := db.Where("deceased_id = ?", deceasedID).Order("id").Find(&list).Error

	return list, err
}

func FindOrder(db *gorm.DB, deceasedID, id int) (Order, error) {
	var list []Order
	err := db.Where("id = ? AND deceased_id = ?", id, deceasedID).Limit(1).Find(&list).Error
	if err != nil {
		return Order{}, err
	}
	if len(list) == 0 {
		return Order{}, ErrOrderTaken
	}

	return list[0], nil
}

func HandOver(db *gorm.DB, deceasedID int, ids []int, to, on string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Order{}).
			Where("deceased_id = ? AND id IN ? AND handed_to = ''", deceasedID, ids).
			Updates(map[string]any{"handed_to": to, "handed_on": on})
		if result.Error != nil {
			return result.Error
		}
		if int(result.RowsAffected) != len(uniqueIDs(ids)) {
			return ErrOrderTaken
		}

		return nil
	})
}

func ReturnToPool(db *gorm.DB, deceasedID int, ids ...int) error {
	ids = uniqueIDs(ids)
	return db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Order{}).Where("id IN ? AND deceased_id = ? AND handed_to <> ''", ids, deceasedID).
			Updates(map[string]any{"handed_to": "", "handed_on": ""})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 || int(result.RowsAffected) != len(ids) {
			return ErrOrderTaken
		}

		return nil
	})
}

func RestoreOrder(db *gorm.DB, deceasedID, id int) error {
	result := db.Unscoped().Model(&Order{}).Where("id = ? AND deceased_id = ? AND deleted_at IS NOT NULL", id, deceasedID).Update("deleted_at", nil)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrOrderTaken
	}

	return nil
}

func FindDeletedOrder(db *gorm.DB, deceasedID, id int) (Order, error) {
	var list []Order
	err := db.Unscoped().Where("id = ? AND deceased_id = ? AND deleted_at IS NOT NULL", id, deceasedID).Limit(1).Find(&list).Error
	if err != nil {
		return Order{}, err
	}
	if len(list) == 0 {
		return Order{}, ErrOrderTaken
	}

	return list[0], nil
}

func DeleteOrder(db *gorm.DB, deceasedID, id int) error {
	result := db.Where("id = ? AND deceased_id = ?", id, deceasedID).Delete(&Order{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrOrderTaken
	}

	return nil
}

func TakeOrders(tx *gorm.DB, deceasedID int, ids []int) ([]Order, error) {
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return nil, nil
	}

	var list []Order
	err := tx.Where("deceased_id = ? AND id IN ? AND handed_to = ''", deceasedID, ids).Order("id").Find(&list).Error
	if err != nil {
		return nil, err
	}
	if len(list) != len(ids) {
		return nil, ErrOrderTaken
	}

	err = tx.Delete(&Order{}, ids).Error
	if err != nil {
		return nil, err
	}

	return list, nil
}

func uniqueIDs(ids []int) []int {
	unique := make([]int, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}

	return unique
}
