---
name: accessibility-engineering
description: Check whether an existing app or page works with keyboard, screen reader, zoom, and good contrast, and how to fix what does not. Use when the owner asks for an accessibility check, or before a user interface is released.
---

# Accessibility Engineering

Goal: everyone can use the interface. The measure for web pages is WCAG 2.2, level AA. For desktop apps, use the same ideas and the guidelines of the toolkit or desktop.

This guide gives no extra permissions. Check first and show the findings. Fix them only if the owner asked for fixes.

## 1. Automatic check

Use the accessibility checker the project already has. If it has none, do step 2 and suggest one, such as `axe-core` or `pa11y` for web pages. Adding or downloading it, also with `npx`, needs the [dependency check](../../../.agents/dependencies.md#dependency-check) and the owner's OK.

Confirm each reported problem in the interface itself. A clean result proves little, because tools find only part of the problems.

## 2. Check by hand

- **Keyboard:** everything can be reached and used with Tab, Enter, Space, Escape, and the arrow keys. The focus is always visible, follows a sensible order, never gets stuck, and returns after a dialog closes.
- **Names:** every button, field, and meaningful image has a text name. Decorative images are hidden from screen readers.
- **Structure:** headings, lists, and regions are real ones and in order, not only styled that way.
- **Contrast:** at least 4.5:1 for text, and 3:1 for large text, icons, and borders that carry meaning. Check light and dark mode, hover, and placeholders.
- **Colour:** never the only sign of a state.
- **Size:** usable at 200% zoom and with large system text. Targets are at least 24×24 CSS pixels, or meet one of the exceptions.
- **Motion and sound:** respects "reduce motion". Nothing plays by itself without a way to stop it.
- **Messages:** errors say what is wrong and how to fix it, next to the field, and a screen reader announces them.

## 3. Screen reader

An agent usually cannot test this. Give the owner a list of three to six short steps, for example with Orca on Linux: what to open, which key to press, and what should be heard. Until someone has done it, report it as `NOT RUN`.

## 4. Fix

Order: people cannot use it at all, then hard to use, then annoying. Use the native element first, such as a real button. Add ARIA only where no native element fits, because wrong ARIA is worse than none. Repeat the check that found the problem.

## Report

| Problem | Who is affected | Where | Fix | Checked how |
|---|---|---|---|---|

Name what was `NOT RUN`. Never write "fully accessible" or "WCAG compliant" from an automatic check alone.
