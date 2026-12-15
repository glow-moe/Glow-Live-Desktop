// Package live reads Riot's Live Client Data API, served over HTTPS with a
// self-signed Riot cert on 127.0.0.1:2999 only while a game is running.
package live

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/glow-moe/glow-collector/internal/jsonx"
)

const endpoint = "https://127.0.0.1:2999/liveclientdata/allgamedata"

// ErrNoGame means the local API isn't answering (no game in progress).
var ErrNoGame = errors.New("no live game")

// client trusts the Riot self-signed cert (localhost only) and fails fast.
var client = &http.Client{
	Timeout: 3 * time.Second,
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // #nosec G402 - localhost Riot cert
	},
}

// AllGameData is the subset of /allgamedata the HUD needs.
type AllGameData struct {
	ActivePlayer ActivePlayer `json:"activePlayer"`
	AllPlayers   []Player     `json:"allPlayers"`
	Events       struct {
		Events []Event `json:"Events"`
	} `json:"events"`
	GameData GameData `json:"gameData"`
}

type ActivePlayer struct {
	Abilities     Abilities     `json:"abilities"`
	ChampionStats ChampionStats `json:"championStats"`
	CurrentGold   float64       `json:"currentGold"`
	FullRunes     FullRunes     `json:"fullRunes"`
	Level         int           `json:"level"`
	SummonerName  string        `json:"summonerName"`
	RiotID        string        `json:"riotId"`
	RiotIDName    string        `json:"riotIdGameName"`
}

type Ability struct {
	AbilityLevel int `json:"abilityLevel"`
}

type Abilities struct {
	Q Ability `json:"Q"`
	W Ability `json:"W"`
	E Ability `json:"E"`
	R Ability `json:"R"`
}

type ChampionStats struct {
	AbilityPower  float64 `json:"abilityPower"`
	Armor         float64 `json:"armor"`
	AttackDamage  float64 `json:"attackDamage"`
	AttackSpeed   float64 `json:"attackSpeed"`
	CritChance    float64 `json:"critChance"`
	AbilityHaste  float64 `json:"abilityHaste"`
	CurrentHealth float64 `json:"currentHealth"`
	MaxHealth     float64 `json:"maxHealth"`
	MagicResist   float64 `json:"magicResist"`
	MoveSpeed     float64 `json:"moveSpeed"`
	ResourceValue float64 `json:"resourceValue"`
	ResourceMax   float64 `json:"resourceMax"`
}

type FullRunes struct {
	Keystone          Rune   `json:"keystone"`
	PrimaryRuneTree   Rune   `json:"primaryRuneTree"`
	SecondaryRuneTree Rune   `json:"secondaryRuneTree"`
	StatRunes         []Rune `json:"statRunes"`
	// The full page in slot order: keystone, 3 primary minors, 2 secondary.
	GeneralRunes []Rune `json:"generalRunes"`
}

type Rune struct {
	DisplayName    string `json:"displayName"`
	RawDescription string `json:"rawDescription"`
	RawDisplayName string `json:"rawDisplayName"`
	ID             int    `json:"id"`
}

type Player struct {
	ChampionName    string  `json:"championName"`
	RawChampionName string  `json:"rawChampionName"`
	IsBot           bool    `json:"isBot"`
	IsDead          bool    `json:"isDead"`
	RespawnTimer    float64 `json:"respawnTimer"`
	Items           Items   `json:"items"`
	Level           int     `json:"level"`
	// "TOP", "JUNGLE", "MIDDLE", "BOTTOM", "UTILITY", or "" when the queue has none.
	Position       string        `json:"position"`
	RiotID         string        `json:"riotId"`
	RiotIDName     string        `json:"riotIdGameName"`
	Scores         Scores        `json:"scores"`
	SkinID         int           `json:"skinID"`
	SkinName       string        `json:"skinName"`
	SummonerName   string        `json:"summonerName"`
	SummonerSpells SummonerSpell `json:"summonerSpells"`
	Team           string        `json:"team"`
}

type Item struct {
	ItemID int `json:"itemID"`
	Slot   int `json:"slot"`
}

// Items is a player's items. For a player the game can't look up (Practice
// Tool's target dummy) Riot sends {"error": "Unable to find player"} instead
// of a list: that reads as no items rather than failing the whole frame.
type Items []Item

func (it *Items) UnmarshalJSON(b []byte) error {
	var list []Item
	if json.Unmarshal(b, &list) != nil {
		*it = nil
		return nil
	}
	*it = list
	return nil
}

type Scores struct {
	Assists    int     `json:"assists"`
	CreepScore int     `json:"creepScore"`
	Deaths     int     `json:"deaths"`
	Kills      int     `json:"kills"`
	WardScore  float64 `json:"wardScore"`
}

// SpellSlot is one summoner spell. displayName is in the game's language
// ("Sıçra" on a Turkish client); rawDisplayName is the same in every language
// ("GeneratedTip_SummonerSpell_SummonerFlash_DisplayName").
type SpellSlot struct {
	DisplayName    string `json:"displayName"`
	RawDisplayName string `json:"rawDisplayName"`
}

type SummonerSpell struct {
	SummonerSpellOne SpellSlot `json:"summonerSpellOne"`
	SummonerSpellTwo SpellSlot `json:"summonerSpellTwo"`
}

type Event struct {
	EventID      int      `json:"EventID"`
	EventName    string   `json:"EventName"`
	EventTime    float64  `json:"EventTime"`
	KillerName   string   `json:"KillerName"`
	VictimName   string   `json:"VictimName"`
	Assisters    []string `json:"Assisters"`
	Recipient    string   `json:"Recipient"`
	DragonType   string   `json:"DragonType"`
	TurretKilled string   `json:"TurretKilled"`
	KillStreak   int      `json:"KillStreak"`
	Stolen       string   `json:"Stolen"`
	// Ace: the player who killed the last enemy, and their team ("ORDER" / "CHAOS").
	Acer      string `json:"Acer"`
	AcingTeam string `json:"AcingTeam"`
	// Result is GameEnd's "Win" or "Lose".
	Result string `json:"Result"`
}

type GameData struct {
	GameMode  string  `json:"gameMode"`
	GameTime  float64 `json:"gameTime"`
	MapName   string  `json:"mapName"`
	MapNumber int     `json:"mapNumber"`
}

// FetchRaw returns the raw /allgamedata bytes. Returns ErrNoGame when the client
// isn't in a game (connection refused / timeout).
func FetchRaw() ([]byte, error) {
	resp, err := client.Get(endpoint)
	if err != nil {
		return nil, ErrNoGame
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrNoGame
	}
	return io.ReadAll(resp.Body)
}

// Parse decodes raw /allgamedata bytes into the subset we use.
func Parse(b []byte) (*AllGameData, error) {
	var d AllGameData
	if err := jsonx.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	// Practice Tool's target dummies are in allPlayers with no champion; they
	// aren't players.
	players := d.AllPlayers[:0]
	for _, p := range d.AllPlayers {
		if p.ChampionName != "" || p.RawChampionName != "" {
			players = append(players, p)
		}
	}
	d.AllPlayers = players
	return &d, nil
}

// Fetch reads and decodes /allgamedata once.
func Fetch() (*AllGameData, error) {
	b, err := FetchRaw()
	if err != nil {
		return nil, err
	}
	return Parse(b)
}
