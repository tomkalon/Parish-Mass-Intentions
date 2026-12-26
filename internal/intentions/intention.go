package intentions

import "time"

type Intention struct {
	ID              int       `json:"id"`
	MassAt          time.Time `json:"mass_at" gorm:"index;index:idx_intentions_series_mass,priority:2"`
	Content         string    `json:"content"`
	IsOutsideParish bool      `json:"is_outside_parish"`
	IsPlaceholder   bool      `json:"is_placeholder" gorm:"not null;default:false"`
	IsGregorian     bool      `json:"is_gregorian" gorm:"not null;default:false"`
	IsDeceased      bool      `json:"is_deceased" gorm:"not null;default:false"`
	IsHidden        bool      `json:"is_hidden" gorm:"not null;default:false"`
	Amount          Grosze    `json:"amount" gorm:"not null;default:0"`
	SeriesID        int       `json:"series_id" gorm:"index:idx_intentions_series_mass,priority:1;not null;default:0"`
	AcceptedOn      string    `json:"accepted_on" gorm:"not null;default:''"`
	FixedID         int       `json:"fixed_id" gorm:"not null;default:0"`
	DeceasedID      int       `json:"deceased_id" gorm:"index;not null;default:0"`
	OrderedBy       string    `json:"ordered_by" gorm:"not null;default:''"`
	Bold            string    `json:"bold,omitempty" gorm:"not null;default:''"`
}

// FromFixed tells that the Mass was loaded with a fixed intention of the
// schedule. A negative FixedID means somebody replaced it with an ordinary one.
func (i Intention) FromFixed() bool {
	return i.FixedID != 0
}

func (i Intention) FixedReplaced() bool {
	return i.FixedID < 0
}

func (i *Intention) SetFixedReplaced(replaced bool) {
	i.FixedID = max(i.FixedID, -i.FixedID)
	if replaced {
		i.FixedID = -i.FixedID
	}
}

type Input struct {
	MassAt          string `json:"mass_at" validate:"required,datetime=2006-01-02 15:04,quarter_hour"`
	Content         string `json:"content" validate:"required,max=500"`
	IsOutsideParish bool   `json:"is_outside_parish"`
	IsGregorian     bool   `json:"is_gregorian"`
	IsDeceased      bool   `json:"is_deceased"`
	IsHidden        bool   `json:"is_hidden"`
	Amount          Grosze `json:"amount" validate:"amount"`
	AcceptedOn      string `json:"accepted_on" validate:"omitempty,datetime=2006-01-02"`
	OrderedBy       string `json:"ordered_by" validate:"max=200"`
}

func (i *Intention) Apply(input Input) {
	i.MassAt, _ = time.ParseInLocation(MassAtLayout, input.MassAt, TimeZone)
	i.Content = input.Content
	i.IsOutsideParish = input.IsOutsideParish
	i.IsGregorian = input.IsGregorian
	i.IsDeceased = input.IsDeceased || input.IsGregorian
	i.IsHidden = input.IsHidden
	i.Amount = input.Amount
	if input.AcceptedOn != "" {
		i.AcceptedOn = input.AcceptedOn
	}
	i.OrderedBy = input.OrderedBy
	i.IsPlaceholder = false
}
