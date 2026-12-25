package funeral

import (
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"

	"go-parafia/internal/intentions"
)

var ErrOrderTaken = errors.New("order is no longer in the pool")

const unplanned = "intention_id = 0 AND series_id = 0"

type Order struct {
	ID          int               `json:"id"`
	DeceasedID  int               `json:"deceased_id" gorm:"index;not null"`
	OrderedBy   string            `json:"ordered_by" gorm:"not null;default:''"`
	Amount      intentions.Grosze `json:"amount" gorm:"not null;default:0"`
	AcceptedOn  string            `json:"accepted_on" gorm:"not null;default:''"`
	HandedTo    string            `json:"handed_to" gorm:"not null;default:''"`
	HandedOn    string            `json:"handed_on" gorm:"not null;default:''"`
	IntentionID int               `json:"intention_id" gorm:"index;not null;default:0"`
	SeriesID    int               `json:"series_id" gorm:"index;not null;default:0"`
	CreatedAt   time.Time         `json:"created_at"`
	DeletedAt   gorm.DeletedAt    `json:"-" gorm:"index"`
}

func (Order) TableName() string {
	return "funeral_orders"
}

func (o Order) InPool() bool {
	return o.HandedTo == "" && !o.Planned()
}

func (o Order) Handed() bool {
	return o.HandedTo != "" && !o.Planned()
}

func (o Order) Planned() bool {
	return o.IntentionID > 0 || o.SeriesID > 0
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
			orders[i].IntentionID, orders[i].SeriesID = 0, 0
			orders[i].CreatedAt = now.In(intentions.TimeZone)
		}

		return tx.Create(&orders).Error
	})
}

func Orders(db *gorm.DB, deceasedID int) ([]Order, error) {
	var list []Order
	err := db.Where("deceased_id = ? AND "+unplanned, deceasedID).Order("id").Find(&list).Error

	return list, err
}

func LoadOrders(db *gorm.DB, ids []int) ([]Order, error) {
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return nil, nil
	}

	var found []Order
	err := db.Where("id IN ?", ids).Find(&found).Error
	if err != nil {
		return nil, err
	}

	list := make([]Order, 0, len(found))
	for _, id := range ids {
		if i := slices.IndexFunc(found, func(o Order) bool { return o.ID == id }); i >= 0 {
			list = append(list, found[i])
		}
	}

	return list, nil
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
			Where("deceased_id = ? AND id IN ? AND handed_to = '' AND "+unplanned, deceasedID, ids).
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

func UpdateOrder(db *gorm.DB, deceasedID int, o Order) error {
	fields := map[string]any{"ordered_by": o.OrderedBy, "amount": o.Amount, "accepted_on": o.AcceptedOn}
	query := db.Model(&Order{}).Where("id = ? AND deceased_id = ? AND "+unplanned, o.ID, deceasedID)
	if o.HandedTo == "" {
		query = query.Where("handed_to = ''")
	} else {
		query = query.Where("handed_to <> ''")
		fields["handed_to"], fields["handed_on"] = o.HandedTo, o.HandedOn
	}

	result := query.Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrOrderTaken
	}

	return nil
}

func ReturnToPool(db *gorm.DB, deceasedID int, ids ...int) error {
	ids = uniqueIDs(ids)
	return db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Order{}).Where("id IN ? AND deceased_id = ? AND handed_to <> '' AND "+unplanned, ids, deceasedID).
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
	result := db.Where("id = ? AND deceased_id = ? AND "+unplanned, id, deceasedID).Delete(&Order{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrOrderTaken
	}

	return nil
}

func TakeOrders(tx *gorm.DB, deceasedID int, ids []int, planned intentions.Intention) error {
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return nil
	}

	link := map[string]any{"intention_id": planned.ID, "series_id": 0}
	if planned.SeriesID > 0 {
		link = map[string]any{"intention_id": 0, "series_id": planned.SeriesID}
	}
	query := tx.Model(&Order{}).Where("deceased_id = ? AND id IN ? AND "+unplanned, deceasedID, ids)
	if !planned.IsOutsideParish {
		query = query.Where("handed_to = ''")
	}
	result := query.Updates(link)
	if result.Error != nil {
		return result.Error
	}
	if int(result.RowsAffected) != len(ids) {
		return ErrOrderTaken
	}

	return nil
}

func PlannedOrders(db *gorm.DB, intention intentions.Intention) ([]Order, error) {
	if intention.ID == 0 && intention.SeriesID == 0 {
		return nil, nil
	}

	var list []Order
	err := db.Where("(intention_id > 0 AND intention_id = ?) OR (series_id > 0 AND series_id = ?)", intention.ID, intention.SeriesID).
		Order("id").Find(&list).Error

	return list, err
}

func Release(tx *gorm.DB, deleted []intentions.Intention) (map[int][]int, error) {
	if len(deleted) == 0 {
		return nil, nil
	}

	ids := make([]int, 0, len(deleted))
	firstOf := make(map[int]intentions.Intention)
	for _, intention := range deleted {
		ids = append(ids, intention.ID)
		if intention.SeriesID == 0 {
			continue
		}
		if first, ok := firstOf[intention.SeriesID]; !ok || intention.MassAt.Before(first.MassAt) {
			firstOf[intention.SeriesID] = intention
		}
	}

	var emptied []int
	for seriesID := range firstOf {
		var left int64
		err := tx.Model(&intentions.Intention{}).Where("series_id = ? AND id NOT IN ?", seriesID, ids).Count(&left).Error
		if err != nil {
			return nil, err
		}
		if left == 0 {
			emptied = append(emptied, seriesID)
		}
	}

	query := tx.Where("intention_id IN ?", ids)
	if len(emptied) > 0 {
		query = tx.Where("intention_id IN ? OR series_id IN ?", ids, emptied)
	}
	var orders []Order
	err := query.Order("id").Find(&orders).Error
	if err != nil {
		return nil, err
	}
	if len(orders) == 0 {
		return nil, nil
	}

	byID := make(map[int]intentions.Intention, len(deleted))
	for _, intention := range deleted {
		byID[intention.ID] = intention
	}

	released := make(map[int][]int)
	freed := make([]int, 0, len(orders))
	for _, o := range orders {
		owner := o.IntentionID
		if o.SeriesID > 0 {
			owner = firstOf[o.SeriesID].ID
		} else if mass, ok := byID[o.IntentionID]; ok {
			err := tx.Model(&Order{}).Where("id = ?", o.ID).Updates(map[string]any{"ordered_by": mass.OrderedBy, "amount": mass.Amount, "accepted_on": mass.AcceptedOn}).Error
			if err != nil {
				return nil, err
			}
		}
		released[owner] = append(released[owner], o.ID)
		freed = append(freed, o.ID)
	}

	err = tx.Model(&Order{}).Where("id IN ?", freed).Updates(map[string]any{"intention_id": 0, "series_id": 0}).Error
	if err != nil {
		return nil, err
	}

	return released, nil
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

func SeriesOrders(db *gorm.DB, deceasedID, seriesID int) ([]Order, error) {
	var list []Order
	err := db.Where("deceased_id = ? AND series_id = ?", deceasedID, seriesID).Order("id").Find(&list).Error

	return list, err
}

func OrdersInSeries(db *gorm.DB, deceasedID int) (map[int][]Order, error) {
	var list []Order
	err := db.Where("deceased_id = ? AND series_id > 0", deceasedID).Order("id").Find(&list).Error
	if err != nil {
		return nil, err
	}

	bySeries := make(map[int][]Order)
	for _, o := range list {
		bySeries[o.SeriesID] = append(bySeries[o.SeriesID], o)
	}

	return bySeries, nil
}

// SetSeriesOrders makes ids the orders paid by the series: orders left out go
// back to the pool, new ones must come from the pool.
func SetSeriesOrders(tx *gorm.DB, deceasedID, seriesID int, ids []int) (added, removed []Order, err error) {
	ids = uniqueIDs(ids)
	current, err := SeriesOrders(tx, deceasedID, seriesID)
	if err != nil {
		return nil, nil, err
	}

	for _, o := range current {
		if !slices.Contains(ids, o.ID) {
			removed = append(removed, o)
		}
	}
	var wanted []int
	for _, id := range ids {
		if !slices.ContainsFunc(current, func(o Order) bool { return o.ID == id }) {
			wanted = append(wanted, id)
		}
	}

	if len(wanted) > 0 {
		err = tx.Where("deceased_id = ? AND id IN ? AND handed_to = '' AND "+unplanned, deceasedID, wanted).Find(&added).Error
		if err != nil {
			return nil, nil, err
		}
		if len(added) != len(wanted) {
			return nil, nil, ErrOrderTaken
		}
	}

	if len(removed) > 0 {
		back := make([]int, 0, len(removed))
		for _, o := range removed {
			back = append(back, o.ID)
		}
		err = tx.Model(&Order{}).Where("id IN ? AND series_id = ?", back, seriesID).Update("series_id", 0).Error
		if err != nil {
			return nil, nil, err
		}
	}
	if len(wanted) > 0 {
		err = tx.Model(&Order{}).Where("id IN ?", wanted).Update("series_id", seriesID).Error
		if err != nil {
			return nil, nil, err
		}
	}

	return added, removed, nil
}

func HandedMasses(db *gorm.DB, deceasedID int) (map[int]string, error) {
	var list []Order
	err := db.Where("deceased_id = ? AND intention_id > 0 AND handed_to <> ''", deceasedID).Find(&list).Error
	if err != nil {
		return nil, err
	}

	handed := make(map[int]string, len(list))
	for _, o := range list {
		handed[o.IntentionID] = o.HandedTo
	}

	return handed, nil
}
