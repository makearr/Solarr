package app

import "github.com/makearr/Solarr/internal/media/comic"

// comicPages reads the pages of a comic archive for the web reader.
func (p *process) comicPages() *comic.PageReader { return &comic.PageReader{FS: p.fsys} }
