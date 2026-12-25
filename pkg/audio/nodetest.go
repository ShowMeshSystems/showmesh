package audio

// NodeTestSessionID is the one session a node plays an audio test in. It is
// reserved: no other command or configured action may create or start it, and
// an agent never restores it as playing.
const NodeTestSessionID SessionID = "node-test"
