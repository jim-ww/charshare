package store

// BeforeStep is called before every disk operation, which fails with its error.
func (f *File) BeforeStep(step func() error) { f.beforeStep = step }
