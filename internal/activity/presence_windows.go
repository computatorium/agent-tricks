package activity

// renameAttempts allows one retry: a reader that has the presence file open
// makes the replacing rename fail for that moment.
const renameAttempts = 2
