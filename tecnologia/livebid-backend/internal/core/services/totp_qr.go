package services

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpDigits      = 6
	totpPeriodSec   = 30
	totpSecretBytes = 20
)

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret genera un secreto aleatorio criptográfico de 160 bits en Base32 (RFC 6238 / RFC 4226).
func GenerateTOTPSecret() (string, error) {
	raw := make([]byte, totpSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base32NoPad.EncodeToString(raw), nil
}

// FormatTOTPSecretHuman agrupa la llave Base32 en bloques de 4 caracteres para lectura manual cómoda.
func FormatTOTPSecretHuman(secret string) string {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	var parts []string
	for i := 0; i < len(clean); i += 4 {
		end := i + 4
		if end > len(clean) {
			end = len(clean)
		}
		parts = append(parts, clean[i:end])
	}
	return strings.Join(parts, " ")
}

// BuildOTPAuthURI construye el URI estándar compatible con Google Authenticator, Authy y Microsoft Authenticator.
func BuildOTPAuthURI(issuer, accountEmail, secret string) string {
	iss := strings.TrimSpace(issuer)
	if iss == "" {
		iss = "LiveBid"
	}
	acct := strings.TrimSpace(accountEmail)
	if len(acct) > 54 {
		acct = acct[:54]
	}
	cleanSecret := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	label := url.PathEscape(iss + ":" + acct)
	return fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=%s", label, url.QueryEscape(cleanSecret), url.QueryEscape(iss))
}

// GenerateTOTPCodeAt calcula el código TOTP de 6 dígitos (RFC 6238, HMAC-SHA1, ventana de 30s) para un instante dado.
func GenerateTOTPCodeAt(secret string, at time.Time) (string, error) {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	clean = strings.TrimRight(clean, "=")
	key, err := base32NoPad.DecodeString(clean)
	if err != nil || len(key) == 0 {
		return "", errors.New("totp: invalid base32 secret")
	}

	counter := uint64(at.Unix() / totpPeriodSec)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)

	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	binCode := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])

	otp := binCode % 1_000_000
	return fmt.Sprintf("%06d", otp), nil
}

// VerifyTOTPCode valida un código TOTP de 6 dígitos con tolerancia de ±1 ventana de 30s (RFC 6238 §5.2).
func VerifyTOTPCode(secret, rawCode string, now time.Time) bool {
	code := strings.TrimSpace(rawCode)
	if !isSixDigits(code) {
		return false
	}
	for _, delta := range []time.Duration{0, -30 * time.Second, 30 * time.Second} {
		expected, err := GenerateTOTPCodeAt(secret, now.Add(delta))
		if err != nil {
			return false
		}
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

// -----------------------------------------------------------------------------
// Generador Local de Código QR ISO/IEC 18004 (Byte Mode, ECC Nivel L, v1..v6)
// Cero llamadas externas: el secreto TOTP jamás sale del backend de LiveBid.
// -----------------------------------------------------------------------------

type qrVersionSpec struct {
	version    int
	totalData  int
	ecPerBlock int
	numBlocks  int
}

var qrSpecsL = []qrVersionSpec{
	{version: 1, totalData: 19, ecPerBlock: 7, numBlocks: 1},
	{version: 2, totalData: 34, ecPerBlock: 10, numBlocks: 1},
	{version: 3, totalData: 55, ecPerBlock: 15, numBlocks: 1},
	{version: 4, totalData: 80, ecPerBlock: 20, numBlocks: 1},
	{version: 5, totalData: 108, ecPerBlock: 26, numBlocks: 1},
	{version: 6, totalData: 136, ecPerBlock: 18, numBlocks: 2},
}

var (
	gfExp [512]byte
	gfLog [256]byte
)

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func rsRemainder(data []byte, ecLen int) []byte {
	gen := []byte{1}
	for i := 0; i < ecLen; i++ {
		next := make([]byte, len(gen)+1)
		for j, c := range gen {
			next[j] ^= c
			next[j+1] ^= gfMul(c, gfExp[i])
		}
		gen = next
	}
	rem := make([]byte, ecLen)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		if factor != 0 {
			for j := 0; j < ecLen; j++ {
				rem[j] ^= gfMul(gen[j+1], factor)
			}
		}
	}
	return rem
}

func qrFormatInfoBits(eccIndicator, mask int) uint16 {
	data := (eccIndicator << 3) | (mask & 0x07)
	rem := data << 10
	for i := 14; i >= 10; i-- {
		if (rem>>i)&1 != 0 {
			rem ^= 0x537 << (i - 10)
		}
	}
	return uint16(((data << 10) | rem) ^ 0x5412)
}

// RenderQRCodeSVGDataURL codifica texto UTF-8/ASCII (hasta 134 bytes) como SVG QR data URL scaneable.
func RenderQRCodeSVGDataURL(payload string) (string, error) {
	raw := []byte(payload)
	if len(raw) == 0 || len(raw) > 134 {
		return "", errors.New("qr: payload length out of range (1..134 bytes)")
	}

	var spec qrVersionSpec
	for _, s := range qrSpecsL {
		if len(raw)+2 <= s.totalData {
			spec = s
			break
		}
	}

	// 1. Empaquetar flujo de bits en Byte Mode (0100) + longitud (8 bits) + bytes + terminador
	bits := make([]byte, 0, spec.totalData*8)
	appendBits := func(val int, count int) {
		for i := count - 1; i >= 0; i-- {
			bits = append(bits, byte((val>>i)&1))
		}
	}
	appendBits(0b0100, 4)
	appendBits(len(raw), 8)
	for _, b := range raw {
		appendBits(int(b), 8)
	}
	for i := 0; i < 4 && len(bits) < spec.totalData*8; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	dataBytes := make([]byte, len(bits)/8)
	for i := range dataBytes {
		var v byte
		for b := 0; b < 8; b++ {
			v = (v << 1) | bits[i*8+b]
		}
		dataBytes[i] = v
	}
	padSeq := []byte{0xEC, 0x11}
	for idx := 0; len(dataBytes) < spec.totalData; idx++ {
		dataBytes = append(dataBytes, padSeq[idx%2])
	}

	// 2. Codificación Reed-Solomon e intercalado de bloques
	blockSize := spec.totalData / spec.numBlocks
	dataBlocks := make([][]byte, spec.numBlocks)
	ecBlocks := make([][]byte, spec.numBlocks)
	for b := 0; b < spec.numBlocks; b++ {
		dataBlocks[b] = dataBytes[b*blockSize : (b+1)*blockSize]
		ecBlocks[b] = rsRemainder(dataBlocks[b], spec.ecPerBlock)
	}
	finalBytes := make([]byte, 0, spec.totalData+spec.ecPerBlock*spec.numBlocks)
	for i := 0; i < blockSize; i++ {
		for b := 0; b < spec.numBlocks; b++ {
			finalBytes = append(finalBytes, dataBlocks[b][i])
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for b := 0; b < spec.numBlocks; b++ {
			finalBytes = append(finalBytes, ecBlocks[b][i])
		}
	}

	// 3. Construir matriz QR (size = 17 + 4*version)
	size := 17 + 4*spec.version
	dark := make([][]bool, size)
	reserved := make([][]bool, size)
	for r := 0; r < size; r++ {
		dark[r] = make([]bool, size)
		reserved[r] = make([]bool, size)
	}
	setFunc := func(r, c int, isDark bool) {
		if r >= 0 && r < size && c >= 0 && c < size {
			dark[r][c] = isDark
			reserved[r][c] = true
		}
	}

	// Patrones Finder (7x7) + separador blanco (1 módulo)
	placeFinder := func(top, left int) {
		for dr := -1; dr <= 7; dr++ {
			for dc := -1; dc <= 7; dc++ {
				inOuter := dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6
				onBorder := dr == 0 || dr == 6 || dc == 0 || dc == 6
				inCenter := dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4
				setFunc(top+dr, left+dc, inOuter && (onBorder || inCenter))
			}
		}
	}
	placeFinder(0, 0)
	placeFinder(0, size-7)
	placeFinder(size-7, 0)

	// Patrón Alignment único en (size-7, size-7) para versiones 2..6
	if spec.version >= 2 {
		cr, cc := size-7, size-7
		for dr := -2; dr <= 2; dr++ {
			for dc := -2; dc <= 2; dc++ {
				onBorder := dr == -2 || dr == 2 || dc == -2 || dc == 2
				setFunc(cr+dr, cc+dc, onBorder || (dr == 0 && dc == 0))
			}
		}
	}

	// Patrones Timing (fila 6 y columna 6)
	for i := 8; i < size-8; i++ {
		if !reserved[6][i] {
			setFunc(6, i, i%2 == 0)
		}
		if !reserved[i][6] {
			setFunc(i, 6, i%2 == 0)
		}
	}

	// Módulo oscuro fijo y reserva de áreas de formato (15 bits x 2)
	setFunc(size-8, 8, true)
	for i := 0; i < 9; i++ {
		if !reserved[8][i] {
			reserved[8][i] = true
		}
		if !reserved[i][8] {
			reserved[i][8] = true
		}
	}
	for i := 0; i < 8; i++ {
		reserved[8][size-1-i] = true
	}
	for i := 0; i < 7; i++ {
		reserved[size-1-i][8] = true
	}

	// 4. Colocación en zig-zag con máscara 0: (r + c) % 2 == 0
	bitIdx := 0
	totalBits := len(finalBytes) * 8
	upward := true
	for col := size - 1; col > 0; col -= 2 {
		if col == 6 {
			col = 5
		}
		for step := 0; step < size; step++ {
			r := step
			if upward {
				r = size - 1 - step
			}
			for dc := 0; dc < 2; dc++ {
				c := col - dc
				if reserved[r][c] {
					continue
				}
				val := false
				if bitIdx < totalBits {
					val = ((finalBytes[bitIdx/8] >> (7 - (bitIdx % 8))) & 1) == 1
					bitIdx++
				}
				if (r+c)%2 == 0 {
					val = !val
				}
				dark[r][c] = val
			}
		}
		upward = !upward
	}

	// 5. Escribir información de formato (ECC L = 01, Mask 0 = 000 -> 0x77c4)
	fmtWord := qrFormatInfoBits(0b01, 0)
	bitAt := func(posFromMSB int) bool {
		return ((fmtWord >> (14 - posFromMSB)) & 1) == 1
	}
	topLeftCoords := [15][2]int{
		{8, 0}, {8, 1}, {8, 2}, {8, 3}, {8, 4}, {8, 5}, {8, 7}, {8, 8},
		{7, 8}, {5, 8}, {4, 8}, {3, 8}, {2, 8}, {1, 8}, {0, 8},
	}
	splitCoords := [15][2]int{
		{size - 1, 8}, {size - 2, 8}, {size - 3, 8}, {size - 4, 8}, {size - 5, 8}, {size - 6, 8}, {size - 7, 8},
		{8, size - 8}, {8, size - 7}, {8, size - 6}, {8, size - 5}, {8, size - 4}, {8, size - 3}, {8, size - 2}, {8, size - 1},
	}
	for i := 0; i < 15; i++ {
		b := bitAt(i)
		dark[topLeftCoords[i][0]][topLeftCoords[i][1]] = b
		dark[splitCoords[i][0]][splitCoords[i][1]] = b
	}

	// 6. Renderizar SVG vectorial limpio con zona silenciosa de 4 módulos
	const quiet = 4
	viewSize := size + quiet*2
	var svg bytes.Buffer
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="200" height="200" shape-rendering="crispEdges">`, viewSize, viewSize)
	fmt.Fprintf(&svg, `<rect width="%d" height="%d" fill="#ffffff"/>`, viewSize, viewSize)
	svg.WriteString(`<path fill="#0f172a" d="`)
	for r := 0; r < size; r++ {
		for c := 0; c < size; c++ {
			if dark[r][c] {
				fmt.Fprintf(&svg, "M%d,%dh1v1h-1z", c+quiet, r+quiet)
			}
		}
	}
	svg.WriteString(`"/></svg>`)

	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(svg.Bytes()), nil
}
