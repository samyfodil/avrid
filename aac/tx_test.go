package aac

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"testing"
)

// The transforms the AAC decoder sets up, with the scales its init_dsp and
// the SBR and LTP code pass to av_tx_init.
var txConfigs = []struct {
	name    string
	n       int
	inverse bool
	scale   float32
}{
	{"imdct1024", 1024, true, float32((1.0 / 1024) / 32768.0)},
	{"imdct128", 128, true, float32((1.0 / 128) / 32768.0)},
	{"imdct960", 960, true, float32((1.0 / 960) / 32768.0)},
	{"imdct120", 120, true, float32((1.0 / 120) / 32768.0)},
	{"imdct512", 512, true, float32((1.0 / 512) / 32768.0)},
	{"imdct480", 480, true, float32((1.0 / 480) / 32768.0)},
	{"sbrSynth64", 64, true, float32(1.0 / (64 * 32768))},
	{"sbrAnalysis64", 64, true, -2.0 * 32768},
	{"ltp1024", 1024, false, -32786.0*2 + 36},
}

// txInput fills x from an LCG with exactly representable values of one
// kind: 0 uniform in [-1, 1), 1 integers in [-32768, 32768), 2 a sparse
// spectrum of small integers scaled by powers of two, thinning out to high
// frequencies, 3 24-bit mantissas over [2^-60, 2^40), 4 zeros, 5 two
// impulses.
func txInput(x []float32, kind int, seed uint32) {
	n := len(x)
	s := seed
	next := func() uint32 {
		s = s*1664525 + 1013904223
		return s
	}
	for i := range x {
		a, b := next(), next()
		var v float64
		switch kind {
		case 0:
			v = math.Ldexp(float64(int64(a>>8)-1<<23), -23)
		case 1:
			v = float64(int64(a>>16) - 32768)
		case 2:
			if int(a>>24) < 256*(n-i)/n {
				v = math.Ldexp(float64(b>>20&255), int(b>>8&7)-2)
				if b&1 != 0 {
					v = -v
				}
			}
		case 3:
			v = math.Ldexp(float64(a>>8|1<<23), int(b>>8%100)-60-23)
			if b&1 != 0 {
				v = -v
			}
		case 5:
			switch i {
			case int(seed) % n:
				v = 1
			case int(seed*7+3) % n:
				v = -0.5
			}
		}
		x[i] = float32(v)
	}
}

// txRefs are libavutil 58 (FFmpeg 6.1.1) av_tx outputs on an i9-12900HK,
// whose codelets and arithmetic are Chrome 143's bundled FFmpeg's: the
// SHA-256 of the little-endian output and two of its samples, out[0] and
// out[n/2+1].
var txRefs = []struct {
	cfg, kind int
	seed      uint32
	sha       string
	s0, s1    uint32
}{
	{0, 0, 1, "44cfcb99acd177a57b697af3faac47f347a70af97ef5f0a49c70e7d731871dd0", 0xb2cc771e, 0xb4cc7609},
	{0, 0, 2, "c37c5ccc7155b51af992c2055b1916cac67acddb9d861b2813abe690d86c9d6c", 0x34fa94ea, 0xb577398a},
	{0, 0, 3, "f139ff4293bf1a7a776839d8d916254021940d889ded7abf2b0febf3453dce39", 0x34fbf65e, 0xb527770b},
	{0, 1, 4, "e75f18414400f874b02052dba61cea65150a62d19192be00e529665508989785", 0xbb3cdbde, 0xbc1cce88},
	{0, 2, 5, "4a56cfbde677d483ac00c69224655ec2015ca909400a5960aac1a23f8b2d0951", 0xb94ce5d8, 0x39f3f72c},
	{0, 2, 6, "b6b4ef634676a2893fed0ef1d84422fe03c0ed7082c774573f1a2a6c2dacaba4", 0xb9285a7f, 0xbab7f1a9},
	{0, 3, 7, "6ba2ae669bc013d8e554b783239e1cb544bfd202c773b20beb9ace758f76c3da", 0xc6e5fa20, 0x47073995},
	{0, 3, 8, "bf751aee83a55586fe0b6f5cb5c9d929ee13e80b7007c0e2637a50f49a83cdc4", 0xc7996570, 0x480ea21e},
	{0, 4, 9, "1d8e559ed907afb61442328b32c1716e35b49468a58ed9873e442c48161e8b8c", 0x00000000, 0x00000000},
	{0, 5, 10, "931d28f7ddbdc786675ad19dd708885af90132f5992e8c9efb6790e35b360371", 0x311431c2, 0xb286343e},
	{0, 5, 11, "b2da9ae7c3335e91e2b2006319062845a629054cdafb414a1b9a2bbdb2d375f9", 0xb1224123, 0x31d835c4},
	{1, 0, 1, "df2dbdb45f88bd910ece6fcace423250e4e503a66161fe42dcc85e7ba8138676", 0x34fa8762, 0xb3f1a75f},
	{1, 0, 2, "b4beaf43aceac84f6ad079b68e857516de2a930400eb1c8cf05b461f31547c00", 0xb511e669, 0x351b8ce6},
	{1, 0, 3, "ae8ceb011e871129ca65472371eea80123df9019ef7cb548005b3b6e5a5a0049", 0xb4c89c3b, 0x35a658f7},
	{1, 1, 4, "3990c56ea70af702222860aa1fa5578c493cef517708b675b8c8c0b1a8df1063", 0x3ba1b2bb, 0x3b942923},
	{1, 2, 5, "acf0c0df90328317b4ffccc3dce524bfd69cac8c560b70d94b85b45ab5068c8a", 0xba6b4dd0, 0xbae502f1},
	{1, 2, 6, "dcc0b633d5d532952ba92bbd7e2eb035473028db8156e163e01b21367b6be109", 0x3ae2dc80, 0x3b4f36ab},
	{1, 3, 7, "5511c85b1f9aad1ff74505735eeed5943e4d66e416943d824c68cc757a71e557", 0x47f10035, 0xc8302263},
	{1, 3, 8, "8c14bcc397c22cb004670bd09c9673307d78c825df48a24debd5fab424367857", 0xc86d5b0b, 0xc8076a01},
	{1, 4, 9, "dc9813e6de3a426b7b62adf9594a31f012a89d6c3835e59bbb2bf4b5b298892b", 0x00000000, 0x00000000},
	{1, 5, 10, "81bf94302bc1da022e29edde4cf2b776060e251812fccbe191fa9e987603db30", 0x3405519a, 0xb4b21444},
	{1, 5, 11, "5eb627e2f3d6b50e089dba955f0a57981f1661625da3f20bd9e13eca9e3d7df8", 0xb40edef7, 0x3423b9d0},
	{2, 0, 1, "8e1c790c416aa8678704f0bffd2344968a647bbfe89062017584c5da5d7e045a", 0xb443ec02, 0xb50f19d6},
	{2, 0, 2, "9b734521be04e1e4e46edf8333c8a39a548ba95ca22f78a038756c99848ebaf9", 0x34c11a5e, 0xb54f9fab},
	{2, 0, 3, "c6f1327d947613e13bd1e1d2ecc125eb69b7737fc975dc0fa8f43dff379018c9", 0x35005386, 0xb54d4971},
	{2, 1, 4, "eadf432583d5ac24580c6184e58d282c0f29f23af557164873763a463a2c2a0f", 0xbb95ed27, 0xbc80554f},
	{2, 2, 5, "b5c9880da1f00e451828ed441fa3934066a330ebbb505eb5512b6e1ec1ce98ae", 0xb9d7e7b8, 0x385ed045},
	{2, 2, 6, "28870c798678fc3f50ab09f840418fa47a6db8d44feb66ee959440ad4d5d3029", 0xb8c1558b, 0xbaa2e68c},
	{2, 3, 7, "6b17390ac87e02ff6dc67a2d1b05a5abb620ae931c137db97aea8ce42b0f90d0", 0xc6b0f55a, 0x46a6ca05},
	{2, 3, 8, "3774de66e8615444fb9f0c89fa1e14555426a33c5ab3c17532977592373becd9", 0xc7808993, 0x47e7b9d6},
	{2, 4, 9, "ec328f67d66bdee63424daec8680945bdf8fdb6b3926d60cbe76748b4a519bf9", 0x00000000, 0x00000000},
	{2, 5, 10, "8ddf063c92959165fcb3ec29870e9dd4824357db535165520167739af9c1e73c", 0x312892e2, 0xb2928834},
	{2, 5, 11, "84fc19e0c018a9116ca66d6e567fb3b26dcf7d127a3bdec0b6a49becdb846164", 0xb1388f15, 0x31de783e},
	{3, 0, 1, "73a3b42aa8df853e1541aa16be30a04c5a6b7152900df3541cd6b2f089455093", 0x354af531, 0xb3ee1b57},
	{3, 0, 2, "ac1e3e12efe435a7ed4e845c628e4fff36f3e761eaeea3004083b90972563c7d", 0xb54fb994, 0x35824d52},
	{3, 0, 3, "e8ebbd9a666991f5c17bb11c36883ee8ac0c06dcdbdbaae8d1668ffb206b5354", 0xb505f17e, 0x354ab354},
	{3, 1, 4, "9d204b1dd9c5a04a5145e3c2a7240b36ca4985fbfbe24613c62dd66c25fb7eba", 0x3bf39b98, 0x3c069402},
	{3, 2, 5, "f92776671e74999461d9d7574fe584bdefb258b4d610f52bed32eebe739460ac", 0xb8abd4d5, 0xb8c5b282},
	{3, 2, 6, "0349fc1a60d6008fa20e17a29791b8248db8b391eb9fc0b917e293ff5c071b97", 0x3b176de6, 0x3b586917},
	{3, 3, 7, "f9ae19af739d7f393c78c5a1369b198f04b319225cb0855b86899b701e5c2a00", 0x478f51d8, 0xc804b0c9},
	{3, 3, 8, "719579c54d19a15cf55ab34b5358ddbac5dd32202a68a5d9b3f296a326c1258a", 0xc860fa4d, 0xc82ba8d5},
	{3, 4, 9, "4b48f21a4b7a02bfbec19ef880a967a02334a3cdcef8ae83de2ef327ba8bc5dd", 0x00000000, 0x00000000},
	{3, 5, 10, "f28456b5619b362bc52508cec6081a8e5493d7597420ef6e487e92fe9d5e231f", 0x34156cf8, 0xb4ba09b3},
	{3, 5, 11, "b380f11075023d91bc4ab026f70042a5ddcff28e0126a8197e88b895d3fb0be3", 0xb41fa2f4, 0x343be2ab},
	{4, 0, 1, "5f495e438eb1aa3b0a30910dadeda37deb3f4c3cb1924fcb3bb63fb55ad5938e", 0xb4845b78, 0xb50dda83},
	{4, 0, 2, "e2bccb57ee0be0da3b980c24b4315fd2a3fbee9a9cc6b40a4fa6589278ac9bbb", 0x35883230, 0x32ee06bc},
	{4, 0, 3, "c3802fbbfa07e8cd5d3cc25b1c7b22c44191a06538391e3ec7caf6617e3bc475", 0x34b76f34, 0xb54ab520},
	{4, 1, 4, "ccbc94c77258be958e6d1d3d379bf87dc3db27c75ab6ed365bb5f18c225a5b06", 0x3cac961c, 0xbba09e2e},
	{4, 2, 5, "848462ccb2311d31e4850c34c6bd81cc3e66e35907e842267a30be8bb6c4dcaf", 0xba534925, 0x3b0cda8c},
	{4, 2, 6, "c6025d65dba01708ea6bc557c196f5cc856fbe611f53fed087efaad912ab2fe3", 0x3a9050c2, 0xb8e6c0ed},
	{4, 3, 7, "c5e59e71525df4c6d95de01335a12e5d8b997985d87e8d81ea6a13bc451b2f1a", 0x47ca8d6c, 0x460cfded},
	{4, 3, 8, "c910dbe54c0975a4717c98c09245e0fe010d757d5ce78e8ae9565c4b78f8742e", 0x46f181b5, 0xc80f2ae3},
	{4, 4, 9, "f6ca966187f89ea8e02503740e92ff7c519868ac35e72ecf6eb515ee04cd3a20", 0x00000000, 0x00000000},
	{4, 5, 10, "fc795c4873e1cf261c414308735e6a70f38b22ed2e608530f4e35f2f288e6793", 0x32137566, 0xb337ba60},
	{4, 5, 11, "c7fb769a35fd5f5b49921b2f87401a953b8ed7f2ae4490037875dd48c3d829ba", 0xb22149d3, 0x320408f2},
	{5, 0, 1, "790c1f913c38a21e6318f3de24fb0e16055e26afa729a43069fe07236d0b58cc", 0xb48f72f5, 0xb53654d9},
	{5, 0, 2, "aeb5568d3da8bba9cf0dabd77bedac9bdcf0f80996988b55b9e13ccac5386f2e", 0x359e02db, 0x3484b277},
	{5, 0, 3, "06fd71094d40d098017e3bdfd2c49a4b8bf3f28eacb0edcb2c1c72879edf9b17", 0x34f39422, 0xb4dea4c7},
	{5, 1, 4, "8705879944fd574766932cfc9fed49b6683eecf365b4ffc55b01925d771340b0", 0x3c95fb83, 0xbbbff20c},
	{5, 2, 5, "2abea5dff7a761b23a069b90f8828b5cbf42c49ca0f15dc114383e16da79d128", 0xba4f915d, 0x3b0683da},
	{5, 2, 6, "ddc7f9972b2e8091989126c5e6f3ef0b0c0f221b274800ed9e7eb850c62ec9d4", 0x3ab62a7d, 0xb848a677},
	{5, 3, 7, "27e29bc51794ab267be70b9edfa85f008c58c20d67858a858bda20a1cff4c3b0", 0x47f409ce, 0x46703b8e},
	{5, 3, 8, "930aca07c57db58ae00677b02f60126098bb0e3a512ac265a5365343d7fa603d", 0x4745293e, 0xc8062d48},
	{5, 4, 9, "f4f480596ce9e1ce5cccabcb87d1c44a957968c3e6969e30d6cd39fe51fb9615", 0x00000000, 0x00000000},
	{5, 5, 10, "71efefb591c0df859ed94b0784a21a321e753a1c3e4b1877b6bcb437cf5beb7c", 0x32279f26, 0xb34b3974},
	{5, 5, 11, "311a93fec4cad87e0112c8e728eff07b4ec03ced978d869b6b2ea348bb6d756a", 0xb2374f1a, 0x32064a9a},
	{6, 0, 1, "8e836cfdb8105cded557ba63f06018dea0f340caadcab2e21e95620860e2bb24", 0x35b8bd2c, 0xb604a9f5},
	{6, 0, 2, "8fd3886cab87465c0d0e712dafbdf5c2271c7ed20b545ebaa4f3ec84e6bd8985", 0xb595b6fe, 0xb4655466},
	{6, 0, 3, "2a66c0c72f3815803cb1c644d0ea4b082bff7156eb933088ee176d0a72afb646", 0xb587dac5, 0xb63036f1},
	{6, 1, 4, "70fcc1a21b5199c2b2e790c2cbb24aed3b0f835beb44265460743888af887e81", 0x3d8a0f1f, 0x3db71abc},
	{6, 2, 5, "da33c8d222f2cddaf30d492162cd7b3c180fd58c5932d016ce85dec005cf2fa6", 0x3ac05691, 0x3b03de2e},
	{6, 2, 6, "f7bf390c8d1d618d019cfb478b001ccd3bc216315b063db5f94be85bd6b35f09", 0x3b1da000, 0xba8980ee},
	{6, 3, 7, "5ecc3c32b40fe05821309f596fb34838d5ba66a0c50f01b9f88ef18b763880bd", 0x47f72cf7, 0x4680009d},
	{6, 3, 8, "6c939b927b48643a585d1c56c4b04cecf927d15f5da32a94560c312df497f329", 0x46bec3af, 0x47564ec5},
	{6, 4, 9, "aefece689fd50713085f38c8efad1607a09bff6567b4e1effee314f345e5adae", 0x00000000, 0x00000000},
	{6, 5, 10, "d51c1300e00ccf7c58365982ccb5ec8460ffa6638d0fe5fd8efd59efa22a7e84", 0x343da461, 0xb4f4ffa8},
	{6, 5, 11, "aa88abdbc7fedc32f37c748a06df766b9240770366701007207aed59f07f0dc0", 0xb47376cd, 0xb4841255},
	{7, 0, 1, "cb030345987f0724a6bbeead8642dac48c45c66e41329c827ef2a506a4c74992", 0xc838bd2b, 0x4884a9f6},
	{7, 0, 2, "0e074b2b730874f48ecc504904082dbc264479e5f9852f85741d64ef4c16dee7", 0x4815b6fd, 0x46e5546f},
	{7, 0, 3, "3c7ef6569135e0dc9a97792bcd6dbe69017d4932a7486310b2bf303458f8aa6b", 0x4807dac5, 0x48b036f1},
	{7, 1, 4, "f229e7b6286c0e8761f087820fa7519e426f4f80ac667b9fef83c4749a6c0b9b", 0xd00a0f1f, 0xd0371abb},
	{7, 2, 5, "3ff9e8f8e39579fc03823fa3da45bb019cd01a5df02323ca87b0d39776a3bd34", 0xcd405692, 0xcd83de2f},
	{7, 2, 6, "34a24af43db847fe5430a907e11801fe8e33ba360d748d3b2c1584ce565e8ab7", 0xcd9da000, 0x4d0980f0},
	{7, 3, 7, "f7ec9b4d4c4cf4409f19c87c16d82db56905f619eaf1f99006f1e73cb4a267e4", 0xda772cf6, 0xd900009f},
	{7, 3, 8, "827ee4d8213b15d1f7d5b2d5b2fd226a9ab1e1910027ae3a1dcc31b9540c2c58", 0xd93ec3b6, 0xd9d64ec2},
	{7, 4, 9, "275fdd12674f0f6eab50eebabfb7f488a10b64f614826f7975eb17f7c1e62a8d", 0x00000000, 0x00000000},
	{7, 5, 10, "104a4032c61afc0becf6d9fc9c4bedac85cfc061dedca67862a5850e1735cb09", 0xc6bda460, 0x4774ffa6},
	{7, 5, 11, "740f3d44dc002f91cacc9ee083297eb83a86ac2eb02a78ba201b1ea938f819d8", 0x46f376cb, 0x47041253},
	{8, 0, 1, "076d4f59d07daf5b3f85c434eab1b58cfaae81e1c4c8ac7d71a07b05820220b9", 0xc9ece3cf, 0xc9cce930},
	{8, 0, 2, "8419ba09db64859ddfa3712e0b7b6169fc6417a9d8c308c79daaddc093c0dfbb", 0xc9076ce3, 0xc8a1d3b4},
	{8, 0, 3, "ea997c7fc09de77f0cf772d674c85faac07af689a2b6467ead12b539fc9a5a42", 0xc76f9292, 0xca22e47a},
	{8, 1, 4, "41680fd26eaf0ef2d5660fde00bc87c28614ee4506ff872e7dccba8991b9eee2", 0xd0924f5d, 0x50a3c6cb},
	{8, 2, 5, "c116f51285acab9708652d14b9fdbe4488d14a6e1987a44df8aaaf6f78c7e190", 0xd0285000, 0x4f8c72f5},
	{8, 2, 6, "a08a0ad6d6ee75a3d7113f08e416ab9637e930bd6f2be4520f080f7f792d042c", 0x501df7a5, 0xcf082d4c},
	{8, 3, 7, "9a78c03b0b3d944edd1cf83e1ec26990b2c8649d887b7c54dd5535d6594db342", 0xdd5f8d6e, 0x5c20722a},
	{8, 3, 8, "5d4c2adc97c842bf93f219e6b05c626cf152bee80e374eef48b6e12cb4824bb8", 0x5d9f6795, 0xdb8dcc26},
	{8, 4, 9, "1d8e559ed907afb61442328b32c1716e35b49468a58ed9873e442c48161e8b8c", 0x00000000, 0x00000000},
	{8, 5, 10, "29e7fc4a187528d573280f0634a4c3a716a3c334fa5e17a25c29a8bf7a3a8992", 0xc6c4a82e, 0xc7553a1a},
	{8, 5, 11, "a4ecb5db5a095ba573ad2cb0f6c3bc0d331c27f07fd38a08961ad4d8efc4b4a7", 0xc6c64068, 0xc6d38cca},
}

func txHash(y []float32) string {
	b := make([]byte, 4*len(y))
	for i, v := range y {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestMDCTMatchesFFmpeg(t *testing.T) {
	ms := make([]*mdct, len(txConfigs))
	for i, c := range txConfigs {
		ms[i] = newMDCT(c.n, c.inverse, c.scale)
	}
	for _, r := range txRefs {
		c := txConfigs[r.cfg]
		in := c.n
		if !c.inverse {
			in *= 2
		}
		x := make([]float32, in)
		y := make([]float32, c.n)
		txInput(x, r.kind, r.seed)
		ms[r.cfg].transform(y, x)
		if got := txHash(y); got != r.sha {
			t.Errorf("%s kind %d seed %d: out[0] %#08x out[n/2+1] %#08x, want %#08x %#08x",
				c.name, r.kind, r.seed, math.Float32bits(y[0]), math.Float32bits(y[c.n/2+1]), r.s0, r.s1)
		}
	}
}

// TestMDCTTables holds the cosine tables and each transform's exp table to
// FFmpeg's, computed by glibc and read back from av_tx contexts.
func TestMDCTTables(t *testing.T) {
	var b []byte
	put := func(v []float32) {
		for _, f := range v {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(f))
		}
	}
	for _, n := range []int{32, 64, 128, 256, 512} {
		put(srTabs[n])
	}
	put(tab53[:])
	for _, c := range txConfigs {
		put(newMDCT(c.n, c.inverse, c.scale).exp)
	}
	h := sha256.Sum256(b)
	if got := hex.EncodeToString(h[:]); got != "93f0c5172a86588109c69e70873c3974084458adba969d4745c2bedd502eb2e9" {
		t.Errorf("tables hash %s", got)
	}
}

func TestMDCTAllocs(t *testing.T) {
	for _, c := range txConfigs {
		m := newMDCT(c.n, c.inverse, c.scale)
		in := c.n
		if !c.inverse {
			in *= 2
		}
		x := make([]float32, in)
		y := make([]float32, c.n)
		txInput(x, 0, 1)
		if a := testing.AllocsPerRun(10, func() { m.transform(y, x) }); a != 0 {
			t.Errorf("%s: %v allocations per transform", c.name, a)
		}
	}
}
