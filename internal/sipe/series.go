package sipe

import (
	"bytes"
	"fmt"
	"time"

	"github.com/agilegeeks/pias-simulator/internal/civil"
	"github.com/agilegeeks/pias-simulator/internal/rxdata"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// Re-exports: the data model lives in rxdata so that the scenario seeder can use it.
type (
	Alloc     = rxdata.Alloc
	SeriesRow = rxdata.SeriesRow
	Doc       = rxdata.Doc
)

var (
	Allocate     = rxdata.Allocate
	ListSeries   = rxdata.ListSeries
	ErrExhausted = rxdata.ErrExhausted
	Number       = rxdata.Number
	Pad          = rxdata.Pad
)

const PrescriberCategory = rxdata.PrescriberCategory

// SeriesXML renders the export described by ePrescriptionSeries.xsd.
func SeriesXML(uic, name string, rows []SeriesRow, now time.Time, loc *time.Location) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `<provider xmlns="%s" code="%s" name="%s" uic="%s" issueDate="%s">`, siui.NS, xmlx.EscapeAttr(uic), xmlx.EscapeAttr(name), xmlx.EscapeAttr(uic), civil.FormatDateTime(now, loc))
	b.WriteString(`<Series>`)
	for _, r := range rows {
		fmt.Fprintf(&b, `<Serie series="%s" firstNo="%s" lastNo="%s" validFrom="%s" generationDate="%s" orgUnitCode="%s" isOnline="%t"/>`,
			r.Series, Pad(r.First), Pad(r.Last), r.ValidFrom, r.Generated, xmlx.EscapeAttr(r.OrgUnit), r.Online)
	}
	b.WriteString(`</Series></provider>`)
	return b.Bytes()
}
