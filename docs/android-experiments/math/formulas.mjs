import { writeFileSync } from "node:fs";
// Formulas of the kind assistant replies contain: [latex, display?]
const F = String.raw;
const list = [
 [F`E = mc^2`], [F`a^2 + b^2 = c^2`], [F`x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`, 1], [F`\sum_{i=1}^{n} i = \frac{n(n+1)}{2}`, 1], [F`\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}`, 1],
 [F`\lim_{x \to 0} \frac{\sin x}{x} = 1`, 1], [F`\prod_{k=1}^{n} k = n!`, 1], [F`e^{i\pi} + 1 = 0`], [F`\alpha + \beta = \gamma`], [F`\nabla \cdot \vec{E} = \frac{\rho}{\varepsilon_0}`, 1],
 [F`\frac{\partial f}{\partial x}`], [F`\mathbb{R}^n`], [F`\mathcal{L}(\theta) = -\sum_i y_i \log \hat{y}_i`, 1], [F`\mathbf{A}\mathbf{x} = \mathbf{b}`], [F`\begin{pmatrix} a & b \\ c & d \end{pmatrix}`, 1],
 [F`\begin{bmatrix} 1 & 0 \\ 0 & 1 \end{bmatrix}`, 1], [F`\begin{cases} x & \text{if } x \ge 0 \\ -x & \text{otherwise} \end{cases}`, 1], [F`\begin{aligned} a &= b + c \\ &= d \end{aligned}`, 1], [F`\begin{align} a &= b \\ c &= d \end{align}`, 1], [F`\begin{vmatrix} a & b \\ c & d \end{vmatrix} = ad - bc`, 1],
 [F`O(n \log n)`], [F`\Theta(n^2)`], [F`P(A \mid B) = \frac{P(B \mid A) P(A)}{P(B)}`, 1], [F`\binom{n}{k} = \frac{n!}{k!(n-k)!}`, 1], [F`\sqrt[3]{x}`],
 [F`\overline{x}`], [F`\hat{\theta}`], [F`\tilde{x}`], [F`\vec{v} \times \vec{w}`], [F`\dot{x} = \ddot{y}`],
 [F`x \in \mathbb{Z}, \forall y \exists z`], [F`A \cup B \cap C \subseteq D`], [F`\neg p \land q \lor r \implies s`], [F`a \le b \ne c \approx d \equiv e`], [F`\left( \frac{a}{b} \right)^2`, 1],
 [F`\left\{ x \,\middle|\, x > 0 \right\}`, 1], [F`\lfloor x \rfloor + \lceil y \rceil`], [F`\|x\|_2 = \sqrt{\sum_i x_i^2}`, 1], [F`\langle u, v \rangle`], [F`f: X \to Y`],
 [F`\underbrace{a + b}_{c}`, 1], [F`\overbrace{x + y}^{z}`, 1], [F`\boxed{x = 42}`, 1], [F`\cancel{x}`], [F`\color{red}{x} + y`],
 [F`\textbf{bold} \textit{italic} \mathrm{d}x`], [F`\operatorname{softmax}(z)_i = \frac{e^{z_i}}{\sum_j e^{z_j}}`, 1], [F`\arg\max_x f(x)`, 1], [F`\mathbb{E}[X] = \sum_x x\,p(x)`, 1], [F`\sigma^2 = \mathrm{Var}(X)`],
 [F`H_2O`], [F`10^{-3}\,\text{m/s}`], [F`90^\circ`], [F`\ce{H2O}`], [F`x_{i,j}^{(k)}`],
 [F`\frac{d}{dx}\left[\int_a^x f(t)\,dt\right] = f(x)`, 1], [F`\oint_C \vec{F} \cdot d\vec{r}`, 1], [F`\iint_D f(x,y)\,dA`, 1], [F`\sum_{\substack{i=1 \\ i \ne j}}^{n} a_i`, 1], [F`\lim\limits_{n\to\infty} a_n`],
 [F`\mathfrak{g}`], [F`\mathsf{T}`], [F`\mathtt{code}`], [F`\hbar \omega`], [F`\ell_1`],
 [F`\dfrac{a}{b} + \tfrac{c}{d}`], [F`a \cdot b \times c \div d`], [F`\pm \mp`], [F`\infty \propto \partial`], [F`\ldots \cdots \vdots \ddots`],
 [F`\stackrel{\text{def}}{=}`], [F`\overset{?}{=}`], [F`\underset{x}{\min}`], [F`\xrightarrow{f}`], [F`\rightarrow \Rightarrow \leftrightarrow \mapsto`],
 [F`\text{中文说明：} x > 0`], [F`\quad a \qquad b`], [F`\begin{array}{cc} a & b \\ c & d \end{array}`, 1], [F`\tag{1} a = b`, 1], [F`\displaystyle \sum_{i} x_i`],
 [F`\frac{1}{1 + \frac{1}{1 + \frac{1}{x}}}`, 1], [F`\sqrt{1 + \sqrt{1 + \sqrt{x}}}`, 1], [F`\left. \frac{df}{dx} \right|_{x=0}`, 1], [F`\mathbf{W}^{\top}`], [F`\phantom{x} y`],
];
writeFileSync("formulas.json", JSON.stringify(list.map(([tex, d]) => ({ tex, display: !!d })))); console.log("formulas", list.length);
