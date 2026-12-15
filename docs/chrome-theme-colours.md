# Chrome's theme colours as account colours

An account's colour in `config.json` has three values (`light`, `dark` and
`xterm`: see [Colours and Chromes](../README.md#colours-and-chromes)). This
page gives a set of values for each colour in Chrome's own theme picker, so
that an account can have the same colour in three places:

- the Chrome profile a person uses for that account in their everyday Chrome,
  coloured with Chrome's picker;
- the account's `claude-chrome` Chromes, coloured by the theme extension from
  `light` and `dark`;
- the terminal (the status line, the picker, `list`), coloured with `xterm`.

Chrome's picker ("Customize Chrome", "Pick a theme color"), in dark mode:

![Chrome's theme colour picker, 15 colours in three rows](images/chrome-theme-colours/picker.png)

## The colours

| Swatch | Colour, and where it is in the picker | Swatch: top, accent | Chrome's window with it picked (dark mode) | Terminal (xterm) | In kitty, through tmux | Use it? |
|---|---|---|---|---|---|---|
| <img src="images/chrome-theme-colours/chrome-blue.png" width="68" alt="Blue swatch"> | Blue<br>row 1, 1st | `#0842a0`<br>`#a8c7fa` | <img src="images/chrome-theme-colours/window-blue.png" width="312" alt="Chrome's window with Blue picked"><br>frame `#1f2020`, toolbar `#3d3e3d` | 33 (`#0087ff`) | <img src="images/chrome-theme-colours/term-blue.png" width="392" alt="xterm 33 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-grey.png" width="68" alt="Grey swatch"> | Grey<br>row 1, 2nd | `#474747`<br>`#a8c7fa` | not captured | 250 (`#bcbcbc`) | <img src="images/chrome-theme-colours/term-grey.png" width="392" alt="xterm 250 in kitty through tmux"> | Skip: too close to Slate, and to the grey of an account with no colour (xterm 243) |
| <img src="images/chrome-theme-colours/chrome-navy.png" width="68" alt="Navy swatch"> | Navy<br>row 1, 3rd | `#1f467e`<br>`#aac7ff` | <img src="images/chrome-theme-colours/window-navy.png" width="312" alt="Chrome's window with Navy picked"><br>frame `#172030`, toolbar `#333c4d` | 68 (`#5f87d7`) | <img src="images/chrome-theme-colours/term-navy.png" width="392" alt="xterm 68 in kitty through tmux"> | Skip: too close to Blue |
| <img src="images/chrome-theme-colours/chrome-steel.png" width="68" alt="Steel blue swatch"> | Steel blue<br>row 1, 4th | `#3b475e`<br>`#bac7e3` | <img src="images/chrome-theme-colours/window-steel.png" width="312" alt="Chrome's window with Steel blue picked"><br>frame `#1c2027`, toolbar `#383b43` | 110 (`#87afd7`) | <img src="images/chrome-theme-colours/term-steel.png" width="392" alt="xterm 110 in kitty through tmux"> | Skip: too close to Blue and Slate |
| <img src="images/chrome-theme-colours/chrome-slate.png" width="68" alt="Slate swatch"> | Slate<br>row 1, 5th | `#39494c`<br>`#b8cacd` | <img src="images/chrome-theme-colours/window-slate.png" width="312" alt="Chrome's window with Slate picked"><br>frame `#182123`, toolbar `#343d3f` | 109 (`#87afaf`) | <img src="images/chrome-theme-colours/term-slate.png" width="392" alt="xterm 109 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-teal.png" width="68" alt="Teal swatch"> | Teal<br>row 1, 6th | `#005049`<br>`#74d7cb` | <img src="images/chrome-theme-colours/window-teal.png" width="312" alt="Chrome's window with Teal picked"><br>frame `#092421`, toolbar `#27403c` | 43 (`#00d7af`) | <img src="images/chrome-theme-colours/term-teal.png" width="392" alt="xterm 43 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-green.png" width="68" alt="Green swatch"> | Green<br>row 2, 1st | `#23501b`<br>`#a0d490` | <img src="images/chrome-theme-colours/window-green.png" width="312" alt="Chrome's window with Green picked"><br>frame `#162312`, toolbar `#313f2c` | 70 (`#5faf00`) | <img src="images/chrome-theme-colours/term-green.png" width="392" alt="xterm 70 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-sage.png" width="68" alt="Sage swatch"> | Sage<br>row 2, 2nd | `#3f4a3c`<br>`#becab8` | <img src="images/chrome-theme-colours/window-sage.png" width="312" alt="Chrome's window with Sage picked"><br>frame `#1b211a`, toolbar `#373d35` | 151 (`#afd7af`) | <img src="images/chrome-theme-colours/term-sage.png" width="392" alt="xterm 151 in kitty through tmux"> | Skip: too close to Slate in a terminal |
| <img src="images/chrome-theme-colours/chrome-citron.png" width="68" alt="Citron swatch"> | Citron<br>row 2, 3rd | `#544600`<br>`#dec663` | <img src="images/chrome-theme-colours/window-citron.png" width="312" alt="Chrome's window with Citron picked"><br>frame `#251f07`, toolbar `#423b20` | 178 (`#d7af00`) | <img src="images/chrome-theme-colours/term-citron.png" width="392" alt="xterm 178 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-orange.png" width="68" alt="Orange swatch"> | Orange<br>row 2, 4th | `#713704`<br>`#ffb787` | <img src="images/chrome-theme-colours/window-orange.png" width="312" alt="Chrome's window with Orange picked"><br>frame `#2f1b0c`, toolbar `#4f3625` | 208 (`#ff8700`) | <img src="images/chrome-theme-colours/term-orange.png" width="392" alt="xterm 208 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-brown.png" width="68" alt="Brown swatch"> | Brown<br>row 2, 5th | `#574236`<br>`#dec1b1` | <img src="images/chrome-theme-colours/window-brown.png" width="312" alt="Chrome's window with Brown picked"><br>frame `#281d16`, toolbar `#463931` | 137 (`#af875f`) | <img src="images/chrome-theme-colours/term-brown.png" width="392" alt="xterm 137 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-rose.png" width="68" alt="Rose swatch"> | Rose<br>row 2, 6th | `#753041`<br>`#ffb1c0` | <img src="images/chrome-theme-colours/window-rose.png" width="312" alt="Chrome's window with Rose picked"><br>frame `#30191e`, toolbar `#4f3439` | 204 (`#ff5f87`) | <img src="images/chrome-theme-colours/term-rose.png" width="392" alt="xterm 204 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-mauve.png" width="68" alt="Mauve swatch"> | Mauve<br>row 3, 1st | `#574145`<br>`#ddbfc3` | <img src="images/chrome-theme-colours/window-mauve.png" width="312" alt="Chrome's window with Mauve picked"><br>frame `#281c1f`, toolbar `#46383a` | 181 (`#d7afaf`) | <img src="images/chrome-theme-colours/term-mauve.png" width="392" alt="xterm 181 in kitty through tmux"> | Skip: too close to Brown |
| <img src="images/chrome-theme-colours/chrome-pink.png" width="68" alt="Pink swatch"> | Pink<br>row 3, 2nd | `#693364`<br>`#f6b0ea` | <img src="images/chrome-theme-colours/window-pink.png" width="312" alt="Chrome's window with Pink picked"><br>frame `#2b1a28`, toolbar `#493545` | 213 (`#ff87ff`) | <img src="images/chrome-theme-colours/term-pink.png" width="392" alt="xterm 213 in kitty through tmux"> | Use |
| <img src="images/chrome-theme-colours/chrome-violet.png" width="68" alt="Violet swatch"> | Violet<br>row 3, 3rd | `#513a7a`<br>`#d4bbff` | <img src="images/chrome-theme-colours/window-violet.png" width="312" alt="Chrome's window with Violet picked"><br>frame `#231c2f`, toolbar `#3f384c` | 141 (`#af87ff`) | <img src="images/chrome-theme-colours/term-violet.png" width="392" alt="xterm 141 in kitty through tmux"> | Use |

- **Colour** is a description. The names are not Chrome's own labels: the
  position in the picker says which swatch is meant.
- **Swatch: top, accent** were read from the picture of the picker above:
  the top half and the bottom-left quarter of each circle.
- **Chrome's window with it picked** is the right-hand end of the tab strip
  and toolbar of a Chrome with that swatch picked, in dark mode. The frame
  (the tab strip) and the toolbar (and the active tab) were read from it.
  The window is far darker and greyer than the swatch: every frame is close
  to black with a tint of the colour, and Blue, Chrome's default, has no
  tint at all. Grey was not captured.
- **Terminal** was chosen by eye, to look like the swatch and to read on a
  dark background. It is not the nearest xterm colour to the frame: for the
  dark frames that is a colour too dark to read (22 for Green, for example).
- **Use it?** Ten of the fifteen are told apart at a glance in a terminal.
  Five look too much like a neighbour there and are best left unused:
  - Navy and Steel blue look like Blue;
  - Grey looks like Slate, and like the grey of an account without a colour
    (xterm 243);
  - Sage looks like Slate;
  - Mauve looks like Brown.

The ten together, as the terminal shows them:

| | | | | |
|---|---|---|---|---|
| Blue 33 | Slate 109 | Teal 43 | Green 70 | Citron 178 |
| Orange 208 | Brown 137 | Rose 204 | Pink 213 | Violet 141 |

## Giving an account one of them

`light` is the frame, `dark` is the accent, `xterm` is the terminal colour:

| Colour | Command |
|---|---|
| Blue | `claude-profile colour ACCOUNT --light '#0842a0' --dark '#a8c7fa' --xterm 33` |
| Slate | `claude-profile colour ACCOUNT --light '#39494c' --dark '#b8cacd' --xterm 109` |
| Teal | `claude-profile colour ACCOUNT --light '#005049' --dark '#74d7cb' --xterm 43` |
| Green | `claude-profile colour ACCOUNT --light '#23501b' --dark '#a0d490' --xterm 70` |
| Citron | `claude-profile colour ACCOUNT --light '#544600' --dark '#dec663' --xterm 178` |
| Orange | `claude-profile colour ACCOUNT --light '#713704' --dark '#ffb787' --xterm 208` |
| Brown | `claude-profile colour ACCOUNT --light '#574236' --dark '#dec1b1' --xterm 137` |
| Rose | `claude-profile colour ACCOUNT --light '#753041' --dark '#ffb1c0' --xterm 204` |
| Pink | `claude-profile colour ACCOUNT --light '#693364' --dark '#f6b0ea' --xterm 213` |
| Violet | `claude-profile colour ACCOUNT --light '#513a7a' --dark '#d4bbff' --xterm 141` |

The account's `claude-chrome` Chromes take the new colour when they are next
started: their frame is `light` itself, as the theme extension sets it.

The everyday Chrome can be given the colour in two ways:

- **Chrome's picker.** In the profile used for the account, open
  `chrome://settings/manageProfile` and pick the swatch at the position the
  table gives. In dark mode this gives only a faint tint of the colour (see
  the window column above), so the profile does not look like the account's
  `claude-chrome` Chromes.
- **The account's theme extension**, for the same frame as its
  `claude-chrome` Chromes. In the profile, open `chrome://extensions`, turn
  on "Developer mode", choose "Load unpacked" and select
  `~/.local/share/claude-chrome/themes/<account>/` (the account's address
  with dashes, such as `claude-example-com`). `claude-chrome` writes that
  directory when it starts one of the account's Chromes, so start one after
  changing the colour.

## How the pictures were made

- The swatches are cut from the picture of the picker.
- Each terminal picture is a screenshot of kitty running tmux
  (`default-terminal tmux-256color`), on a nested X display, with a kitty
  background of `#252b35`. The account part of each line is drawn with
  `ESC[38;5;Nm`, as the status line draws it, and the block with
  `ESC[48;5;Nm`.
- Taken on 15 December 2026 with Chrome's picker as it was then. Chrome has
  changed these colours between versions: when the picker no longer matches
  the picture above, the values here are out of date.
