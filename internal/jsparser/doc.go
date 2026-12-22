// Package jsparser parses JavaScript the way clio does: clio reads the body of a Freedom UI page with
// Acornima 1.7.0 and refuses the body with Acornima's message, so this package is a port of that parser
// and not another one. It accepts the same scripts, refuses the others with the same text at the same
// line and column, and builds the same tree.
//
// The options are fixed to those of Acornima's "new Parser()": a script, not a module, in ECMAScript
// 2026, without decorators and other proposals.
//
// Acornima (BSD-3-Clause, Copyright (c) Adam Simon) is itself a port of acorn (MIT, Copyright (C)
// 2012-2022 by various contributors) and takes its regular expression checks from Esprima.NET
// (BSD-3-Clause, Copyright (c) Sebastien Ros). Their notices are in the file LICENSE of this directory.
//
// Offsets and columns count UTF-16 units, as in .NET and in JavaScript.
package jsparser
