package wspr

import "fmt"

const (
	PowerMinDBm = 0
	PowerMaxDBm = 60
)

var powerCorrection = [10]int{0, -1, 1, 0, -1, 2, 1, 0, -1, 1}

// EffectivePower returns the power level that the WSPR decoder will report
// after applying the protocol's representable-level correction.
func EffectivePower(powerDBm int) (int, error) {
	if powerDBm < PowerMinDBm || powerDBm > PowerMaxDBm {
		return 0, fmt.Errorf("power must be between %d and %d dBm", PowerMinDBm, PowerMaxDBm)
	}
	return powerDBm + powerCorrection[powerDBm%10], nil
}

// packPower returns the seven-bit WSPR power field. Keeping this calculation
// shared prevents message-type packers from implementing different rounding.
func packPower(powerDBm int) (uint64, error) {
	effective, err := EffectivePower(powerDBm)
	if err != nil {
		return 0, err
	}
	return uint64(effective + 64), nil
}
