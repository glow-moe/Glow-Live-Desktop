package orchestrator

import (
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/proc"
)

// The full-screen fallback: a game none of the readers know (an Epic, Xbox,
// EA or Ubisoft game off the site's list, an emulator) still gets clips and
// F8 while it fills the screen. Clips only: nothing goes to glow.moe or
// Discord, since all the app has is an exe name.
//
// Once a full-screen app counts, it stays the game until its process ends, so
// alt-tabbing out doesn't end the "game" (and open Clips) every time.

// notGames fill the screen without being a game: browsers, video players,
// slides, streaming and chat apps, and Windows' own full-screen views.
var notGames = map[string]bool{
	"chrome.exe": true, "msedge.exe": true, "firefox.exe": true, "opera.exe": true, "opera_gx.exe": true,
	"brave.exe": true, "vivaldi.exe": true, "arc.exe": true, "iexplore.exe": true, "zen.exe": true,
	"vlc.exe": true, "mpc-hc.exe": true, "mpc-hc64.exe": true, "mpc-be64.exe": true, "potplayermini64.exe": true,
	"potplayer.exe": true, "mpv.exe": true, "wmplayer.exe": true, "video.ui.exe": true, "microsoft.media.player.exe": true,
	"kodi.exe": true, "plex.exe": true, "netflix.exe": true, "spotify.exe": true,
	"powerpnt.exe": true, "winword.exe": true, "excel.exe": true, "acrord32.exe": true, "acrobat.exe": true,
	"discord.exe": true, "obs64.exe": true, "obs32.exe": true, "streamlabs obs.exe": true, "teams.exe": true,
	"ms-teams.exe": true, "zoom.exe": true, "slack.exe": true, "telegram.exe": true, "whatsapp.exe": true,
	"explorer.exe": true, "applicationframehost.exe": true, "searchhost.exe": true, "startmenuexperiencehost.exe": true,
	"shellexperiencehost.exe": true, "lockapp.exe": true, "textinputhost.exe": true, "photos.exe": true,
	"code.exe": true, "devenv.exe": true, "windowsterminal.exe": true, "steamwebhelper.exe": true, "steam.exe": true,
	"epicgameslauncher.exe": true, "eadesktop.exe": true, "battle.net.exe": true, "riotclientux.exe": true,
	"leagueclientux.exe": true, "upc.exe": true, "ubisoftconnect.exe": true, "xboxpcapp.exe": true, "gamebar.exe": true,
	// Screen capture tools cover the whole screen while you pick an area.
	"snippingtool.exe": true, "screenclippinghost.exe": true, "screensketch.exe": true, "sharex.exe": true,
	"lightshot.exe": true, "greenshot.exe": true, "flameshot.exe": true, "snagit32.exe": true, "snagiteditor.exe": true,
	"picpick.exe": true, "powertoys.exe": true, "magnify.exe": true, "logonui.exe": true, "consent.exe": true,
	"nvidia overlay.exe": true, "nvidia app.exe": true, "nvidia share.exe": true, "medal.exe": true, "outplayed.exe": true,
}

// fullscreenName is the clip's game name from an exe ("EldenRing.exe" ->
// "EldenRing"); "" for one that's never a game.
func fullscreenName(exe string) string {
	if notGames[strings.ToLower(exe)] {
		return ""
	}
	name := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(exe, ".exe"), ".EXE"))
	name = strings.TrimSuffix(name, "-Win64-Shipping")
	name = strings.TrimSuffix(name, "-WinGDK-Shipping")
	return name
}

// fullscreenFor is how long an app must stay in front and full screen before
// it counts: a game does, a snip, a splash or a slideshow preview doesn't.
const fullscreenFor = 10 * time.Second

// fullscreenSteady notes what's in front now and reports whether the same
// process has been there, full screen, for long enough.
func (o *Orchestrator) fullscreenSteady(pid uint32, now time.Time) bool {
	if pid == 0 || pid != o.fsSeenPID {
		o.fsSeenPID, o.fsSeenAt = pid, now
		return false
	}
	return now.Sub(o.fsSeenAt) >= fullscreenFor
}

// fullscreenGame is the game the fallback follows, if any.
func (o *Orchestrator) fullscreenGame() (string, bool) {
	if time.Since(o.fsScanAt) < 2*time.Second {
		return o.fsName, o.fsName != ""
	}
	o.fsScanAt = time.Now()
	// Still running: still the game, in front or not.
	if o.fsPID != 0 && strings.EqualFold(proc.ExeOf(o.fsPID), o.fsExe) {
		return o.fsName, true
	}
	o.fsPID, o.fsExe, o.fsName = 0, "", ""
	pid, exe, ok := proc.FullscreenFront()
	if !ok {
		pid = 0
	}
	name := fullscreenName(exe)
	if name == "" {
		pid = 0
	}
	if o.fullscreenSteady(pid, time.Now()) {
		o.fsPID, o.fsExe, o.fsName = pid, exe, name
	}
	return o.fsName, o.fsName != ""
}
