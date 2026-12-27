---
title: Kuda δ&
fps: 30
width: 1280
height: 720
bpm: 128
duration: 1.4s
layout: center
scene: shader:aurora
---
sound: chime
cues: mark, line
:::motion {cue=mark preset=zoom-punch duration=360}
# Kuda δ&
:::
:::motion {cue=line preset=word-wave stagger=85 duration=260}
## Make every beat count.
:::
---
scene: shader:nebula
transition: slide
layout: left
sound: whoosh
:::motion {preset=blur-in duration=300}
# Set the tempo
:::
:::motion {preset=typewriter duration=80 stagger=13}
```kuda
func beat() -> i32 {
    return 128
}
```
:::
---
scene: shader:prism
transition: zoom
sound: pulse
layout: left
cues: title, steps
:::motion {cue=title preset=zoom-punch duration=300}
# One deck
:::
:::motion {cue=steps preset=stagger-list stagger=180 duration=260}
- Move the words.
- Mix the sound.
- Roll the video.
:::
---
scene: shader:waves
transition: fade
sound: chime
cues: launch, command
:::motion {cue=launch preset=word-wave duration=320 stagger=90}
# Your turn.
:::
:::motion {cue=command preset=blur-in duration=260}
[badge] kuda slides render deck.md --out hype.mp4
:::
