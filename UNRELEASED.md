# Unreleased (dev)

Changes riding the rolling dev build, waiting for the next numbered release. Add
a line here as you build; at release time this list becomes the release notes
and gets cleared.

- Clips (Windows, off until you turn them on in the Clips window): big plays in League, VALORANT, CS2, Dota 2 and Fortnite, wins and Steam achievements save by themselves. F8 saves the last seconds of any game.
- F9 takes a screenshot of the game.
- Post to glow: give a clip or a screenshot a title, cut it, pick the cover, mute it. Clips stay on your PC until you post them, or until Auto-post is on.
- What shows on your Glow page, hidden names and the stream delay are set in the app's Settings now and follow your account.
- When a game ends with clips, the app opens on Clips right away instead of showing a notice.
- Opening a newer download while the app runs now replaces it, instead of bringing the old one back.
- Linking: a Cancel under "Waiting for browser", so a closed or lost glow.moe page doesn't leave you stuck; Link with browser starts a new one.
- Opened from a download, the app comes up on screen and in front instead of only in the tray.
- Java Minecraft (and Lunar, Badlion, Feather, LabyMod) counts as a game: F8 clips work there and it shows as Minecraft. On SplitCraft, SplitCraft's own card stays.
- Clips in any game that fills the screen, even one the app doesn't know (Epic, Xbox, EA, Ubisoft games, emulators): F8 works, nothing goes to your page or Discord for it.
- The "New version" note also shows at the top of Clips and Settings.
- The full-screen fallback waits 10 seconds and ignores screenshot tools, so taking a snip no longer starts recording.
- Minecraft and other games known only by name: the green dot no longer sits on the text, and the name shows once.
- The small window can be moved anywhere and stays there, and it no longer hangs off the edge when Windows display scaling is above 100%.
- Clips: when the graphics card's recorder keeps crashing on a PC, the app moves to the next one (the CPU last, then without sound) instead of restarting forever; the reason goes in the log.
- The "Recording" note shows once per game.
- Clips: a mic that sends a broken sound value no longer stops the recording. If a mic still does, the app records on without it and says so.
- Clips > Sound: the microphone has an on/off switch, the same as Game sound.
- Clips record with sound on PCs where the app downloaded ffmpeg itself (9.1 ended on an option 9.0 took).
- Clips: smoother on busy PCs (the recording runs at normal priority) and on Intel graphics (the picture stays on the graphics card).
- On one of Glow's game servers, Discord says so: the map and its picture, how many are on, and a Join this server button.
- Clips: turning them on asks for a yes to the clip rules (no NSFW, no real-life gore, no hate or harassment, only your own clips). Anyone with Clips on already is asked once.
- Clips: every kill in League, CS2, VALORANT, Dota 2 and Fortnite is saved too (Clips > Recording > Every kill too). They stay on the PC until you post them, save without a sound, have their own Kills filter and go first when the folder is full.
- Updates: the app installs an update only when it's signed by Glow.
- Clips: when glow.moe pauses clips to fix something, the Clips window says so. Nothing records or posts until it's back, and your saved clips stay.
- Clips: a slow penta in League is one clip now. After a kill the app waits for the next one before it saves, up to 30 seconds after a quadra.
- Clips: when you post one, Tab writes its own title in the box so you can add to it.
- Clips: looking at another window during VALORANT doesn't start the recording over anymore.
- The app speaks 19 languages. Turkish and Spanish open by themselves if your PC is in them, the rest are in the globe at the top of the window.
- Clips are sorted by match, with your score and result for League. Star one and it never gets cleaned up.
- Clips record only the game's window, so your desktop and other windows stay out of them.
- Clips > Recording: pick the size (up to 4K) and the frame rate (up to 120).
- Roblox: clips carry the name of the game you were in and a small Roblox mark.
- The clip player fills the screen and takes the clip's own shape, with arrows to the next and the one before.
- Steam: the built-in game table refreshed (20900 games) so new releases get their own "Playing <game>" headline offline too.
