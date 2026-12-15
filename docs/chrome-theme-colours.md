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

| Colour, and where it is in the picker | Swatch | Chrome's window with it picked (dark mode) | Terminal colour, in kitty through tmux | Use it? |
|---|---|---|---|---|
| Blue<br>row 1, 1st | <img src="images/chrome-theme-colours/chrome-blue.png" width="68" alt="Blue swatch"> | <img src="images/chrome-theme-colours/window-blue.png" width="234" alt="Chrome's window with Blue picked"> | <img src="images/chrome-theme-colours/term-blue.png" width="295" alt="xterm 33 in kitty through tmux"> | Use |
| Grey<br>row 1, 2nd | <img src="images/chrome-theme-colours/chrome-grey.png" width="68" alt="Grey swatch"> | not captured | <img src="images/chrome-theme-colours/term-grey.png" width="295" alt="xterm 250 in kitty through tmux"> | Skip: too close to Slate, and to the grey of an account with no colour (xterm 243) |
| Navy<br>row 1, 3rd | <img src="images/chrome-theme-colours/chrome-navy.png" width="68" alt="Navy swatch"> | <img src="images/chrome-theme-colours/window-navy.png" width="234" alt="Chrome's window with Navy picked"> | <img src="images/chrome-theme-colours/term-navy.png" width="295" alt="xterm 68 in kitty through tmux"> | Skip: too close to Blue |
| Steel blue<br>row 1, 4th | <img src="images/chrome-theme-colours/chrome-steel.png" width="68" alt="Steel blue swatch"> | <img src="images/chrome-theme-colours/window-steel.png" width="234" alt="Chrome's window with Steel blue picked"> | <img src="images/chrome-theme-colours/term-steel.png" width="295" alt="xterm 110 in kitty through tmux"> | Skip: too close to Blue and Slate |
| Slate<br>row 1, 5th | <img src="images/chrome-theme-colours/chrome-slate.png" width="68" alt="Slate swatch"> | <img src="images/chrome-theme-colours/window-slate.png" width="234" alt="Chrome's window with Slate picked"> | <img src="images/chrome-theme-colours/term-slate.png" width="295" alt="xterm 109 in kitty through tmux"> | Use |
| Teal<br>row 1, 6th | <img src="images/chrome-theme-colours/chrome-teal.png" width="68" alt="Teal swatch"> | <img src="images/chrome-theme-colours/window-teal.png" width="234" alt="Chrome's window with Teal picked"> | <img src="images/chrome-theme-colours/term-teal.png" width="295" alt="xterm 43 in kitty through tmux"> | Use |
| Green<br>row 2, 1st | <img src="images/chrome-theme-colours/chrome-green.png" width="68" alt="Green swatch"> | <img src="images/chrome-theme-colours/window-green.png" width="234" alt="Chrome's window with Green picked"> | <img src="images/chrome-theme-colours/term-green.png" width="295" alt="xterm 70 in kitty through tmux"> | Use |
| Sage<br>row 2, 2nd | <img src="images/chrome-theme-colours/chrome-sage.png" width="68" alt="Sage swatch"> | <img src="images/chrome-theme-colours/window-sage.png" width="234" alt="Chrome's window with Sage picked"> | <img src="images/chrome-theme-colours/term-sage.png" width="295" alt="xterm 151 in kitty through tmux"> | Skip: too close to Slate in a terminal |
| Citron<br>row 2, 3rd | <img src="images/chrome-theme-colours/chrome-citron.png" width="68" alt="Citron swatch"> | <img src="images/chrome-theme-colours/window-citron.png" width="234" alt="Chrome's window with Citron picked"> | <img src="images/chrome-theme-colours/term-citron.png" width="295" alt="xterm 178 in kitty through tmux"> | Use |
| Orange<br>row 2, 4th | <img src="images/chrome-theme-colours/chrome-orange.png" width="68" alt="Orange swatch"> | <img src="images/chrome-theme-colours/window-orange.png" width="234" alt="Chrome's window with Orange picked"> | <img src="images/chrome-theme-colours/term-orange.png" width="295" alt="xterm 208 in kitty through tmux"> | Use |
| Brown<br>row 2, 5th | <img src="images/chrome-theme-colours/chrome-brown.png" width="68" alt="Brown swatch"> | <img src="images/chrome-theme-colours/window-brown.png" width="234" alt="Chrome's window with Brown picked"> | <img src="images/chrome-theme-colours/term-brown.png" width="295" alt="xterm 137 in kitty through tmux"> | Use |
| Rose<br>row 2, 6th | <img src="images/chrome-theme-colours/chrome-rose.png" width="68" alt="Rose swatch"> | <img src="images/chrome-theme-colours/window-rose.png" width="234" alt="Chrome's window with Rose picked"> | <img src="images/chrome-theme-colours/term-rose.png" width="295" alt="xterm 204 in kitty through tmux"> | Use |
| Mauve<br>row 3, 1st | <img src="images/chrome-theme-colours/chrome-mauve.png" width="68" alt="Mauve swatch"> | <img src="images/chrome-theme-colours/window-mauve.png" width="234" alt="Chrome's window with Mauve picked"> | <img src="images/chrome-theme-colours/term-mauve.png" width="295" alt="xterm 181 in kitty through tmux"> | Skip: too close to Brown |
| Pink<br>row 3, 2nd | <img src="images/chrome-theme-colours/chrome-pink.png" width="68" alt="Pink swatch"> | <img src="images/chrome-theme-colours/window-pink.png" width="234" alt="Chrome's window with Pink picked"> | <img src="images/chrome-theme-colours/term-pink.png" width="295" alt="xterm 213 in kitty through tmux"> | Use |
| Violet<br>row 3, 3rd | <img src="images/chrome-theme-colours/chrome-violet.png" width="68" alt="Violet swatch"> | <img src="images/chrome-theme-colours/window-violet.png" width="234" alt="Chrome's window with Violet picked"> | <img src="images/chrome-theme-colours/term-violet.png" width="295" alt="xterm 141 in kitty through tmux"> | Use |

The values:

| Colour | Swatch top | Swatch accent | Window frame | Window toolbar | Terminal (xterm) |
|---|---|---|---|---|---|
| Blue | `#0842a0` | `#a8c7fa` | `#1f2020` | `#3d3e3d` | 33 (`#0087ff`) |
| Grey | `#474747` | `#a8c7fa` | not captured | not captured | 250 (`#bcbcbc`) |
| Navy | `#1f467e` | `#aac7ff` | `#172030` | `#333c4d` | 68 (`#5f87d7`) |
| Steel blue | `#3b475e` | `#bac7e3` | `#1c2027` | `#383b43` | 110 (`#87afd7`) |
| Slate | `#39494c` | `#b8cacd` | `#182123` | `#343d3f` | 109 (`#87afaf`) |
| Teal | `#005049` | `#74d7cb` | `#092421` | `#27403c` | 43 (`#00d7af`) |
| Green | `#23501b` | `#a0d490` | `#162312` | `#313f2c` | 70 (`#5faf00`) |
| Sage | `#3f4a3c` | `#becab8` | `#1b211a` | `#373d35` | 151 (`#afd7af`) |
| Citron | `#544600` | `#dec663` | `#251f07` | `#423b20` | 178 (`#d7af00`) |
| Orange | `#713704` | `#ffb787` | `#2f1b0c` | `#4f3625` | 208 (`#ff8700`) |
| Brown | `#574236` | `#dec1b1` | `#281d16` | `#463931` | 137 (`#af875f`) |
| Rose | `#753041` | `#ffb1c0` | `#30191e` | `#4f3439` | 204 (`#ff5f87`) |
| Mauve | `#574145` | `#ddbfc3` | `#281c1f` | `#46383a` | 181 (`#d7afaf`) |
| Pink | `#693364` | `#f6b0ea` | `#2b1a28` | `#493545` | 213 (`#ff87ff`) |
| Violet | `#513a7a` | `#d4bbff` | `#231c2f` | `#3f384c` | 141 (`#af87ff`) |

- **Colour** is a description. The names are not Chrome's own labels: the
  position in the picker says which swatch is meant.
- **Swatch top** and **Swatch accent** were read from the picture of the picker above:
  the top half and the bottom-left quarter of each circle.
- **Chrome's window with it picked** is the right-hand end of the tab strip
  and toolbar of a Chrome with that swatch picked, in dark mode. **Window
  frame** (the tab strip) and **Window toolbar** (and the active tab) were
  read from it.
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
  background of `#252b35`, cut down to its three lines of text (tmux's
  status line is cut off). The account part of each line is drawn with
  `ESC[38;5;Nm`, as the status line draws it, and the block with
  `ESC[48;5;Nm`.
- Taken on 15 December 2026 with Chrome's picker as it was then. Chrome has
  changed these colours between versions: when the picker no longer matches
  the picture above, the values here are out of date.
