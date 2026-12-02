package planview

// View is the plan view's frame as text: what `view --once` prints and what a
// caller with no terminal asks for. The live loop does not use it, it paints the
// same rows through the runtime's Screen.
//
// The frame clamps itself: render() cuts the block to the model's geometry, so a
// frame one line taller than the screen cannot scroll the alt screen and push
// the header off the top.
func (m viewModel) View() string { return m.render() }
