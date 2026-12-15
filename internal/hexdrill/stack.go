package hexdrill

import "math/rand"

// StackW and StackH define the Tetris-style layer well on the right pane.
const (
	StackW = 10
	StackH = 12
)

// GarbageColor is the color ID used for decay / corruption garbage rows.
const GarbageColor = 99

// Point is a cell offset inside a piece or board.
type Point struct {
	X int
	Y int
}

// PieceSpec describes a layer piece waiting to drop into the well.
type PieceSpec struct {
	Kind  string
	Color int
	Label string
}

// LockResult reports what happened when the active piece locked.
type LockResult struct {
	Rows   []int // full row indices that were cleared (pre-compression)
	TopOut bool
}

// Piece is the active falling layer block.
type Piece struct {
	Spec  PieceSpec
	Cells []Point
	X     int
	Y     int
	Rot   int
}

// Stack is a small self-contained Tetris well. Rows clear when full; garbage
// rows rise from the bottom when the packet decays or a seam guess is wrong.
type Stack struct {
	W, H   int
	Grid   [][]int // [H][W], 0 empty, otherwise color ID
	Active *Piece
	Queue  []PieceSpec
	rng    *rand.Rand
}

// NewStack creates an empty well.
func NewStack(w, h int, seed int64) Stack {
	if w <= 0 {
		w = StackW
	}
	if h <= 0 {
		h = StackH
	}
	grid := make([][]int, h)
	for y := range grid {
		grid[y] = make([]int, w)
	}
	if seed == 0 {
		seed = 1
	}
	return Stack{
		W:    w,
		H:    h,
		Grid: grid,
		rng:  rand.New(rand.NewSource(seed*7919 + 17)),
	}
}

var pieceBase = map[string][]Point{
	"I": {{0, 0}, {1, 0}, {2, 0}, {3, 0}},
	"O": {{0, 0}, {1, 0}, {0, 1}, {1, 1}},
	"T": {{1, 0}, {0, 1}, {1, 1}, {2, 1}},
	"S": {{1, 0}, {2, 0}, {0, 1}, {1, 1}},
	"Z": {{0, 0}, {1, 0}, {1, 1}, {2, 1}},
	"J": {{0, 0}, {0, 1}, {1, 1}, {2, 1}},
	"L": {{2, 0}, {0, 1}, {1, 1}, {2, 1}},
}

var pieceRotationsCache = map[string][][]Point{}

func pieceRotations(kind string) [][]Point {
	if rots, ok := pieceRotationsCache[kind]; ok {
		return rots
	}
	base, ok := pieceBase[kind]
	if !ok {
		base = pieceBase["O"]
	}
	current := normalizeCells(append([]Point(nil), base...))
	var rots [][]Point
	seen := map[string]bool{}
	for r := 0; r < 4; r++ {
		key := cellsKey(current)
		if !seen[key] {
			seen[key] = true
			rots = append(rots, append([]Point(nil), current...))
		}
		// Rotate clockwise around the origin, then normalize to 0,0.
		next := make([]Point, len(current))
		maxX := 0
		for _, p := range current {
			if p.X > maxX {
				maxX = p.X
			}
		}
		for i, p := range current {
			next[i] = Point{X: maxX - p.Y, Y: p.X}
		}
		current = normalizeCells(next)
	}
	pieceRotationsCache[kind] = rots
	return rots
}

func normalizeCells(cells []Point) []Point {
	if len(cells) == 0 {
		return cells
	}
	minX, minY := cells[0].X, cells[0].Y
	for _, p := range cells[1:] {
		if p.X < minX {
			minX = p.X
		}
		if p.Y < minY {
			minY = p.Y
		}
	}
	out := make([]Point, len(cells))
	for i, p := range cells {
		out[i] = Point{X: p.X - minX, Y: p.Y - minY}
	}
	return out
}

func cellsKey(cells []Point) string {
	b := make([]byte, 0, len(cells)*2)
	for _, p := range cells {
		b = append(b, byte(p.X+16), byte(p.Y+16))
	}
	return string(b)
}

func pieceWidth(cells []Point) int {
	w := 0
	for _, p := range cells {
		if p.X+1 > w {
			w = p.X + 1
		}
	}
	return w
}

// Enqueue appends a layer piece to the spawn queue.
func (s *Stack) Enqueue(spec PieceSpec) {
	if spec.Kind == "" {
		spec.Kind = "O"
	}
	s.Queue = append(s.Queue, spec)
}

// HasQueued reports whether a piece is active or waiting.
func (s *Stack) HasQueued() bool {
	return s.Active != nil || len(s.Queue) > 0
}

// TrySpawn pops the next queued piece into the active slot. It returns topOut
// when the new piece collides immediately at the top of the well.
func (s *Stack) TrySpawn() (spawned bool, topOut bool) {
	if s.Active != nil || len(s.Queue) == 0 {
		return false, false
	}
	spec := s.Queue[0]
	s.Queue = s.Queue[1:]
	rots := pieceRotations(spec.Kind)
	cells := rots[0]
	x := (s.W - pieceWidth(cells)) / 2
	piece := &Piece{Spec: spec, Cells: cells, X: x, Y: 0, Rot: 0}
	if !s.canPlace(cells, x, 0) {
		s.Active = piece
		return true, true
	}
	s.Active = piece
	return true, false
}

func (s *Stack) canPlace(cells []Point, baseX, baseY int) bool {
	for _, p := range cells {
		x := baseX + p.X
		y := baseY + p.Y
		if x < 0 || x >= s.W || y < 0 || y >= s.H {
			return false
		}
		if s.Grid[y][x] != 0 {
			return false
		}
	}
	return true
}

// Move shifts the active piece horizontally.
func (s *Stack) Move(dx int) bool {
	if s.Active == nil || dx == 0 {
		return false
	}
	if s.canPlace(s.Active.Cells, s.Active.X+dx, s.Active.Y) {
		s.Active.X += dx
		return true
	}
	return false
}

// Rotate rotates the active piece clockwise with simple wall kicks.
func (s *Stack) Rotate() bool {
	if s.Active == nil {
		return false
	}
	rots := pieceRotations(s.Active.Spec.Kind)
	if len(rots) <= 1 {
		return false
	}
	nextRot := (s.Active.Rot + 1) % len(rots)
	cells := rots[nextRot]
	for _, kick := range []int{0, -1, 1, -2, 2} {
		if s.canPlace(cells, s.Active.X+kick, s.Active.Y) {
			s.Active.Cells = cells
			s.Active.Rot = nextRot
			s.Active.X += kick
			return true
		}
	}
	// Try lifting one row for I-piece / tight stacks.
	if s.canPlace(cells, s.Active.X, s.Active.Y-1) {
		s.Active.Cells = cells
		s.Active.Rot = nextRot
		s.Active.Y--
		return true
	}
	return false
}

// StepDown drops the active piece one row, locking it if blocked.
func (s *Stack) StepDown() (locked bool, result LockResult) {
	if s.Active == nil {
		return false, LockResult{}
	}
	if s.canPlace(s.Active.Cells, s.Active.X, s.Active.Y+1) {
		s.Active.Y++
		return false, LockResult{}
	}
	return true, s.Lock()
}

// HardDrop slams the active piece to the bottom and locks it.
func (s *Stack) HardDrop() (dropped int, result LockResult) {
	if s.Active == nil {
		return 0, LockResult{}
	}
	for s.canPlace(s.Active.Cells, s.Active.X, s.Active.Y+1) {
		s.Active.Y++
		dropped++
	}
	return dropped, s.Lock()
}

// GhostY returns the landing row for the active piece, or -1 when idle.
func (s *Stack) GhostY() int {
	if s.Active == nil {
		return -1
	}
	y := s.Active.Y
	for s.canPlace(s.Active.Cells, s.Active.X, y+1) {
		y++
	}
	return y
}

// Lock writes the active piece into the grid and clears any full rows.
func (s *Stack) Lock() LockResult {
	res := LockResult{}
	if s.Active == nil {
		return res
	}
	p := s.Active
	for _, c := range p.Cells {
		x := p.X + c.X
		y := p.Y + c.Y
		if y < 0 {
			res.TopOut = true
			continue
		}
		if x < 0 || x >= s.W || y >= s.H {
			continue
		}
		s.Grid[y][x] = p.Spec.Color
	}
	s.Active = nil

	// Find full rows.
	var full []int
	for y := 0; y < s.H; y++ {
		complete := true
		for x := 0; x < s.W; x++ {
			if s.Grid[y][x] == 0 {
				complete = false
				break
			}
		}
		if complete {
			full = append(full, y)
		}
	}
	if len(full) > 0 {
		res.Rows = full
		remove := map[int]bool{}
		for _, y := range full {
			remove[y] = true
		}
		newGrid := make([][]int, 0, s.H)
		for y := 0; y < s.H; y++ {
			if !remove[y] {
				newGrid = append(newGrid, s.Grid[y])
			}
		}
		for len(newGrid) < s.H {
			newGrid = append([][]int{make([]int, s.W)}, newGrid...)
		}
		s.Grid = newGrid
	}
	return res
}

// AddGarbage rises n rows of corrupted bytes from the bottom. Full rows contain
// a hole so they are not instantly cleared; they must be packed around.
func (s *Stack) AddGarbage(n int) (topOut bool) {
	if n <= 0 {
		return false
	}
	for i := 0; i < n; i++ {
		for x := 0; x < s.W; x++ {
			if s.Grid[0][x] != 0 {
				topOut = true
			}
		}
		// Shift everything up one row.
		for y := 0; y < s.H-1; y++ {
			s.Grid[y] = s.Grid[y+1]
		}
		row := make([]int, s.W)
		for x := range row {
			row[x] = GarbageColor
		}
		holes := 1 + s.rng.Intn(2)
		for h := 0; h < holes; h++ {
			row[s.rng.Intn(s.W)] = 0
		}
		s.Grid[s.H-1] = row
		if s.Active != nil {
			s.Active.Y--
			if s.Active.Y < 0 {
				s.Active.Y = 0
			}
			if !s.canPlace(s.Active.Cells, s.Active.X, s.Active.Y) {
				topOut = true
			}
		}
	}
	return topOut
}

// Height returns the number of occupied rows from the top of the stack.
func (s *Stack) Height() int {
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			if s.Grid[y][x] != 0 {
				return s.H - y
			}
		}
	}
	return 0
}

// CellAt returns the settled grid color at x,y plus active piece and ghost
// overlay values for rendering.
func (s *Stack) RenderCells() [][]int {
	out := make([][]int, s.H)
	for y := 0; y < s.H; y++ {
		out[y] = append([]int(nil), s.Grid[y]...)
	}
	if s.Active != nil {
		ghostY := s.GhostY()
		for _, c := range s.Active.Cells {
			gx := s.Active.X + c.X
			gy := ghostY + c.Y
			if gx >= 0 && gx < s.W && gy >= 0 && gy < s.H && out[gy][gx] == 0 {
				out[gy][gx] = -1 // ghost marker
			}
		}
		for _, c := range s.Active.Cells {
			ax := s.Active.X + c.X
			ay := s.Active.Y + c.Y
			if ax >= 0 && ax < s.W && ay >= 0 && ay < s.H {
				out[ay][ax] = s.Active.Spec.Color
			}
		}
	}
	return out
}
