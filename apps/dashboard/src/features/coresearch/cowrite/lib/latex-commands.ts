/**
 * The LaTeX the editor offers after a backslash, as plain data.
 *
 * A command is written as it is inserted. The cursor lands inside its first
 * empty `{}`, or after it when it takes no argument. `package` is what the
 * paper must load for it; without one, plain LaTeX has it.
 */
export interface LatexCommand {
  text: string;
  /** The character it prints, for a symbol. */
  symbol?: string;
  package?: string;
  /** Shown ahead of the rest while little has been typed. */
  common?: boolean;
}
export interface LatexEnvironment {
  name: string;
  /** What follows `\begin{name}`, up to the cursor. */
  open?: string;
  package?: string;
  common?: boolean;
}

const words = (list: string) => list.trim().split(/\s+/);

const COMMON = words(String.raw`
  \section{} \subsection{} \subsubsection{} \paragraph{} \textbf{} \textit{} \emph{} \cite{} \ref{}
  \label{} \footnote{} \item \includegraphics[width=0.9\linewidth]{} \caption{} \frac{}{} \sqrt{}
`);

const PLAIN = words(String.raw`
  \part{} \chapter{} \section*{} \subsection*{} \subsubsection*{} \subparagraph{} \appendix
  \title{} \author{} \date{} \thanks{} \maketitle \today \tableofcontents \listoffigures \listoftables
  \documentclass{} \usepackage{} \input{} \include{} \includeonly{} \bibliography{} \bibliographystyle{}
  \newcommand{}{} \renewcommand{}{} \providecommand{}{} \newenvironment{}{}{} \renewenvironment{}{}{}
  \newtheorem{}{} \newcounter{} \setcounter{}{} \addtocounter{}{} \stepcounter{} \refstepcounter{}
  \arabic{} \roman{} \Roman{} \alph{} \Alph{} \newlength{} \setlength{}{} \addtolength{}{}
  \pageref{} \nocite{} \bibitem{} \index{} \footnotemark \footnotetext{} \marginpar{}
  \addcontentsline{}{}{}
  \textrm{} \textsf{} \texttt{} \textsc{} \textsl{} \textup{} \textmd{} \textnormal{} \underline{}
  \textsuperscript{} \textsubscript{} \verb||
  \bfseries \mdseries \itshape \slshape \scshape \upshape \rmfamily \sffamily \ttfamily \normalfont
  \tiny \scriptsize \footnotesize \small \normalsize \large \Large \LARGE \huge \Huge
  \centering \raggedright \raggedleft \noindent \indent \par \newline \linebreak \nolinebreak
  \newpage \pagebreak \nopagebreak \clearpage \cleardoublepage \pagestyle{} \thispagestyle{}
  \pagenumbering{} \hspace{} \hspace*{} \vspace{} \vspace*{} \hfill \vfill \hfil \hrulefill \dotfill
  \smallskip \medskip \bigskip \quad \qquad \hline \cline{} \multicolumn{}{}{} \tabcolsep
  \arraystretch \linewidth \textwidth \textheight \columnwidth \paperwidth \baselineskip \parindent
  \parskip \mbox{} \makebox{} \fbox{} \framebox{} \parbox{}{} \raisebox{}{} \rule{}{} \phantom{}
  \hphantom{} \vphantom{} \LaTeX \TeX \textbackslash \textasciitilde \textasciicircum \textbar
  \textless \textgreater \ldots \dots \S \P \copyright \pounds \ss \ae \AE \oe \OE \aa \AA \o \O \l \L
  \makeatletter \makeatother \end{} \left(\right) \left[\right] \left\{\right\}
  \bigl \bigr \Bigl \Bigr \biggl \biggr \Biggl \Biggr \big \Big \bigg \Bigg
  \mathrm{} \mathbf{} \mathit{} \mathsf{} \mathtt{} \mathcal{} \mathnormal{} \boldmath
  \displaystyle \textstyle \scriptstyle \scriptscriptstyle \limits \nolimits \stackrel{}{}
  \overline{} \overbrace{} \underbrace{} \overrightarrow{} \overleftarrow{} \widehat{} \widetilde{}
  \hat{} \bar{} \tilde{} \vec{} \dot{} \ddot{} \acute{} \grave{} \check{} \breve{} \mathring{} \not
  \sin \cos \tan \cot \sec \csc \arcsin \arccos \arctan \sinh \cosh \tanh \coth \log \ln \lg \exp
  \lim \limsup \liminf \max \min \sup \inf \arg \det \dim \ker \gcd \deg \hom \Pr \bmod \pmod{}
`);

const PACKAGED: Record<string, string[]> = {
  amsmath: words(String.raw`
    \eqref{} \text{} \dfrac{}{} \tfrac{}{} \cfrac{}{} \binom{}{} \dbinom{}{} \tbinom{}{}
    \operatorname{} \operatorname*{} \DeclareMathOperator{}{} \tag{} \notag \nonumber \intertext{}
    \substack{} \overset{}{} \underset{}{} \boxed{} \boldsymbol{} \xrightarrow{} \xleftarrow{}
    \lvert \rvert \lVert \rVert \dddot{} \numberwithin{}{} \allowdisplaybreaks \implies \impliedby
    \dotsc \dotsb \dotsm \dotsi
  `),
  amssymb: words(String.raw`\mathbb{} \mathfrak{}`),
  amsthm: words(String.raw`\theoremstyle{} \newtheorem*{}{} \qedhere \qedsymbol`),
  mathrsfs: words(String.raw`\mathscr{}`),
  bm: words(String.raw`\bm{}`),
  natbib: words(String.raw`
    \citep{} \citet{} \citep*{} \citet*{} \citealp{} \citealt{} \citeauthor{} \citeyear{}
    \citeyearpar{} \setcitestyle{}
  `),
  biblatex: words(String.raw`
    \parencite{} \textcite{} \autocite{} \footcite{} \fullcite{} \addbibresource{} \printbibliography
  `),
  hyperref: words(String.raw`
    \href{}{} \url{} \autoref{} \nameref{} \hyperref[]{} \hypersetup{} \texorpdfstring{}{} \phantomsection
  `),
  cleveref: words(String.raw`\cref{} \Cref{} \crefrange{}{} \crefname{}{}{}`),
  graphicx: words(String.raw`
    \graphicspath{} \rotatebox{}{} \scalebox{}{} \resizebox{}{}{} \reflectbox{}
  `),
  booktabs: words(String.raw`\toprule \midrule \bottomrule \cmidrule{} \addlinespace`),
  multirow: words(String.raw`\multirow{}{}{}`),
  xcolor: words(String.raw`
    \textcolor{}{} \color{} \colorbox{}{} \fcolorbox{}{}{} \definecolor{}{}{} \pagecolor{}
  `),
  colortbl: words(String.raw`\rowcolor{} \columncolor{} \cellcolor{}`),
  caption: words(String.raw`\captionsetup{} \captionof{}{} \caption*{}`),
  subcaption: words(String.raw`\subcaption{} \subcaptionbox{}{} \subref{}`),
  siunitx: words(String.raw`\SI{}{} \si{} \num{} \ang{} \sisetup{}`),
  'siunitx v3': words(String.raw`\qty{}{} \unit{}`),
  setspace: words(String.raw`\singlespacing \onehalfspacing \doublespacing \setstretch{}`),
  geometry: words(String.raw`\geometry{}`),
  enumitem: words(String.raw`\setlist{}`),
  csquotes: words(String.raw`\enquote{} \textquote{} \blockquote{}`),
  babel: words(String.raw`\selectlanguage{} \foreignlanguage{}{}`),
  float: words(String.raw`\newfloat{}{}{} \floatstyle{}`),
  placeins: words(String.raw`\FloatBarrier`),
  listings: words(String.raw`\lstinline{} \lstinputlisting{} \lstset{}`),
  algpseudocode: words(String.raw`
    \State \If{} \ElsIf{} \Else \EndIf \For{} \ForAll{} \EndFor \While{} \EndWhile \Repeat \Until{}
    \Function{}{} \EndFunction \Procedure{}{} \EndProcedure \Return \Require \Ensure \Comment{}
  `),
  tikz: words(String.raw`\tikz \draw \node \path \fill \filldraw \coordinate \usetikzlibrary{} \tikzset{}`),
  'tikz-cd': words(String.raw`\arrow[]`),
  todonotes: words(String.raw`\todo{} \missingfigure{} \listoftodos`),
  lipsum: words(String.raw`\lipsum`),
  fancyhdr: words(String.raw`\fancyhf{} \fancyhead{} \fancyfoot{} \lhead{} \chead{} \rhead{} \lfoot{} \cfoot{} \rfoot{}`),
};

/** Symbols as `\name character` pairs. */
const pairs = (list: string) => {
  const all = words(list);
  return all.flatMap((text, i) => (i % 2 ? [] : [{ text, symbol: all[i + 1]! }]));
};

const SYMBOLS = pairs(String.raw`
  \alpha α \beta β \gamma γ \delta δ \epsilon ϵ \varepsilon ε \zeta ζ \eta η \theta θ \vartheta ϑ
  \iota ι \kappa κ \lambda λ \mu μ \nu ν \xi ξ \pi π \varpi ϖ \rho ρ \varrho ϱ \sigma σ \varsigma ς
  \tau τ \upsilon υ \phi ϕ \varphi φ \chi χ \psi ψ \omega ω
  \Gamma Γ \Delta Δ \Theta Θ \Lambda Λ \Xi Ξ \Pi Π \Sigma Σ \Upsilon Υ \Phi Φ \Psi Ψ \Omega Ω
  \times × \div ÷ \cdot ⋅ \pm ± \mp ∓ \ast ∗ \star ⋆ \circ ∘ \bullet • \oplus ⊕ \ominus ⊖ \otimes ⊗
  \oslash ⊘ \odot ⊙ \dagger † \ddagger ‡ \amalg ⨿ \cap ∩ \cup ∪ \uplus ⊎ \sqcap ⊓ \sqcup ⊔ \vee ∨
  \wedge ∧ \setminus ∖ \wr ≀ \diamond ⋄ \triangleleft ◁ \triangleright ▷
  \leq ≤ \geq ≥ \le ≤ \ge ≥ \ll ≪ \gg ≫ \neq ≠ \ne ≠ \equiv ≡ \approx ≈ \sim ∼ \simeq ≃ \cong ≅
  \propto ∝ \asymp ≍ \doteq ≐ \prec ≺ \succ ≻ \preceq ⪯ \succeq ⪰ \models ⊨ \perp ⊥ \parallel ∥
  \mid ∣ \vdash ⊢ \dashv ⊣ \subset ⊂ \supset ⊃ \subseteq ⊆ \supseteq ⊇ \sqsubseteq ⊑ \sqsupseteq ⊒
  \in ∈ \ni ∋ \notin ∉ \bowtie ⋈ \smile ⌣ \frown ⌢
  \forall ∀ \exists ∃ \neg ¬ \lnot ¬ \land ∧ \lor ∨ \top ⊤ \bot ⊥ \emptyset ∅ \infty ∞ \partial ∂
  \nabla ∇ \hbar ℏ \ell ℓ \Re ℜ \Im ℑ \aleph ℵ \wp ℘ \imath ı \jmath ȷ \angle ∠ \triangle △ \prime ′
  \flat ♭ \natural ♮ \sharp ♯ \clubsuit ♣ \diamondsuit ♢ \heartsuit ♡ \spadesuit ♠ \surd √
  \sum ∑ \prod ∏ \coprod ∐ \int ∫ \oint ∮ \bigcap ⋂ \bigcup ⋃ \bigsqcup ⨆ \bigvee ⋁ \bigwedge ⋀
  \bigoplus ⨁ \bigotimes ⨂ \bigodot ⨀
  \to → \gets ← \rightarrow → \leftarrow ← \leftrightarrow ↔ \Rightarrow ⇒ \Leftarrow ⇐
  \Leftrightarrow ⇔ \iff ⟺ \longrightarrow ⟶ \longleftarrow ⟵ \longleftrightarrow ⟷ \Longrightarrow ⟹
  \Longleftarrow ⟸ \Longleftrightarrow ⟺ \mapsto ↦ \longmapsto ⟼ \hookrightarrow ↪ \hookleftarrow ↩
  \uparrow ↑ \downarrow ↓ \updownarrow ↕ \Uparrow ⇑ \Downarrow ⇓ \nearrow ↗ \searrow ↘ \swarrow ↙
  \nwarrow ↖ \rightharpoonup ⇀ \rightharpoondown ⇁ \rightleftharpoons ⇌
  \langle ⟨ \rangle ⟩ \lfloor ⌊ \rfloor ⌋ \lceil ⌈ \rceil ⌉ \lbrace { \rbrace } \vert | \Vert ‖
  \cdots ⋯ \vdots ⋮ \ddots ⋱
`);

const AMS_SYMBOLS = pairs(String.raw`
  \varnothing ∅ \therefore ∴ \because ∵ \square □ \blacksquare ■ \lozenge ◊ \bigstar ★ \checkmark ✓
  \nexists ∄ \complement ∁ \leqslant ⩽ \geqslant ⩾ \lesssim ≲ \gtrsim ≳ \subsetneq ⊊ \supsetneq ⊋
  \nsubseteq ⊈ \trianglelefteq ⊴ \trianglerighteq ⊵ \ltimes ⋉ \rtimes ⋊ \vDash ⊨ \Vdash ⊩ \nmid ∤
  \nparallel ∦ \triangleq ≜ \rightsquigarrow ⇝ \twoheadrightarrow ↠ \rightarrowtail ↣ \upharpoonright ↾
  \measuredangle ∡ \beth ℶ
`);

export const LATEX_COMMANDS: LatexCommand[] = [
  ...COMMON.map((text) => ({ text, common: true })),
  ...PLAIN.map((text) => ({ text })),
  ...Object.entries(PACKAGED).flatMap(([name, list]) =>
    list.map((text) => ({ text, package: name })),
  ),
  ...SYMBOLS,
  ...AMS_SYMBOLS.map((symbol) => ({ ...symbol, package: 'amssymb' })),
];

const LISTED = '\n\\item ';
const env = (list: string, extra: Omit<LatexEnvironment, 'name'> = {}): LatexEnvironment[] =>
  words(list).map((name) => ({ name, ...extra }));

/** `figure`, `table` and `equation` have fuller snippets of their own. */
export const LATEX_ENVIRONMENTS: LatexEnvironment[] = [
  ...env('itemize enumerate', { open: LISTED, common: true }),
  ...env('description', { open: '\n\\item[]' }),
  ...env('abstract center flushleft flushright quote quotation verse verbatim titlepage'),
  ...env('displaymath math eqnarray document theorem lemma proposition corollary definition'),
  ...env('remark example'),
  ...env('tabular array minipage thebibliography', { open: '{' }),
  ...env('figure* table*', { open: '[t]\n\\centering\n' }),
  ...env('align', { package: 'amsmath', common: true }),
  ...env('align* equation* gather gather* multline multline* flalign flalign* split aligned', {
    package: 'amsmath',
  }),
  ...env('gathered cases matrix pmatrix bmatrix Bmatrix vmatrix Vmatrix smallmatrix subequations', {
    package: 'amsmath',
  }),
  ...env('alignat alignat*', { package: 'amsmath', open: '{' }),
  ...env('proof', { package: 'amsthm' }),
  ...env('tabularx', { package: 'tabularx', open: '{\\linewidth}{' }),
  ...env('longtable', { package: 'longtable', open: '{' }),
  ...env('subfigure subtable', { package: 'subcaption', open: '{' }),
  ...env('wrapfigure', { package: 'wrapfig', open: '{r}{' }),
  ...env('multicols', { package: 'multicol', open: '{' }),
  ...env('landscape', { package: 'pdflscape' }),
  ...env('algorithm', { package: 'algorithm' }),
  ...env('algorithmic', { package: 'algpseudocode', open: '[1]\n' }),
  ...env('lstlisting', { package: 'listings' }),
  ...env('minted', { package: 'minted', open: '{' }),
  ...env('comment', { package: 'comment' }),
  ...env('tikzpicture', { package: 'tikz' }),
  ...env('tikzcd', { package: 'tikz-cd' }),
];
