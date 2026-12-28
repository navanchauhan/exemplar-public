---
date: 2026-01-01 12:00
description: Synthetic fixture covering the Markdown a draft can hold
tags: AI, Programming
draft: true
---

# Everything at once

<script src="/assets/posts/x/viz.js"></script>

<noscript>
  <div class="note">JavaScript is off.</div>
</noscript>

<style>
.wrapper { width: 100% }

model-viewer { height: 300px }
</style>

Inline $a^2 + b^2 = c^2$ and prices: $362,880 is not math, nor is &#36;5. **Strong**, *em*, ~~gone~~, ==marked==, `code $x$`.

$$
\frac{a}{b} = \sum_{i=1}^{n} i
$$

$$
\begin{align*}
x + \frac{b}{2a} &= \frac{\sqrt{-4ac + b^2}}{2a} \\
x &= 1
\end{align*}
$$

Where <math xmlns="http://www.w3.org/1998/Math/MathML"><mover><mi>Y</mi><mo>^</mo></mover></math> is predicted.

ELIZA,<label for="sn-1" class="sidenote-toggle sidenote-number"></label><input type="checkbox" id="sn-1" class="sidenote-toggle" /><span class="sidenote">Weizenbaum, *CACM*, 1966.</span> a program.

<div class="demo-container" style="padding: 1rem">
<pre>kept  blank

  line</pre>

    <button onclick="go()">Indented after a blank line</button>

</div>

| A | B |
| --- | --- |
| 1 | `two` |

- [x] done
- [ ] open
    - nested

> Quote. <cite>— Someone</cite>

:::info
A notice from Outline.
:::

```mermaid
graph TD; A-->B
```

```python
def greet(name):
    return f"Hello, {name}!"
```

A note.[^1]

[^1]: The footnote.

<dl><dt>Term</dt><dd>Definition</dd></dl>

<svg viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></svg>

<iframe width="300" height="202" src="https://example.com/embed" allowfullscreen></iframe>

<model-viewer src="/assets/x.glb" camera-controls></model-viewer>

![Doubling](fig/a.js)
