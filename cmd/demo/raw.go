package main

import (
	"strconv"

	"github.com/iraajayakumar/sentinel/internal/sim"
)

func appendRawJSON(buffer []byte, event sim.Event) []byte {
	buffer = append(buffer, `{"vin":"`...)
	buffer = append(buffer, event.VIN...)
	buffer = append(buffer, `","ts":`...)
	buffer = strconv.AppendInt(buffer, event.Sample.TimestampMS, 10)
	buffer = append(buffer, `,"lat":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.Sample.LatE6)/1e6, 'f', 6, 64)
	buffer = append(buffer, `,"lon":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.Sample.LonE6)/1e6, 'f', 6, 64)
	buffer = append(buffer, `,"speed_kmh":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.SpeedKmh), 'f', 2, 32)
	buffer = append(buffer, `,"heading":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.Heading), 'f', 2, 32)
	buffer = append(buffer, `,"soc_pct":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.SoCPct), 'f', 2, 32)
	buffer = append(buffer, `,"fuel_pct":`...)
	buffer = strconv.AppendFloat(buffer, float64(event.FuelPct), 'f', 2, 32)
	buffer = append(buffer, `,"odo_m":`...)
	buffer = strconv.AppendInt(buffer, event.Sample.OdoM, 10)
	buffer = append(buffer, `,"dialect":`...)
	buffer = strconv.AppendUint(buffer, uint64(event.Dialect), 10)
	buffer = append(buffer, `,"ignition":`...)
	if event.Ignition {
		buffer = append(buffer, "true"...)
	} else {
		buffer = append(buffer, "false"...)
	}
	buffer = append(buffer, `,"evt":"`...)
	buffer = append(buffer, event.EventType...)
	buffer = append(buffer, `","seq":`...)
	buffer = strconv.AppendUint(buffer, event.Seq, 10)
	buffer = append(buffer, `,"dtc":[`...)
	if event.DTC != "" {
		buffer = append(buffer, `"`...)
		buffer = append(buffer, event.DTC...)
		buffer = append(buffer, `"`...)
	}
	buffer = append(buffer, ']')
	return append(buffer, '}')
}
