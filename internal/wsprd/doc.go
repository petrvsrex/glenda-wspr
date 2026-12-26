// SPDX-License-Identifier: GPL-3.0-or-later

// Package wsprd contains a native-Go implementation of the WSJT-X wsprd
// WSPR-2 receive path, including FFT channelization, candidate acquisition,
// synchronization, soft demodulation, Fano decoding, coherent subtraction,
// and iterative multi-pass orchestration. It remains separate from Glenda's
// earlier experimental decoder so both implementations can be benchmarked
// during migration.
package wsprd
