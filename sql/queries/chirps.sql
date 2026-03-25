-- name: CreateChirp :one
INSERT INTO chirps (id, created_at, updated_at, user_id, body)
VALUES (
    gen_random_uuid(),
    NOW(),
    NOW(),
    $1,
    $2
)
RETURNING *;

-- name: GetChirps :many
SELECT * FROM chirps;

-- name: GetChirpsByUserID :many
SELECT * FROM chirps WHERE user_id = $1;

-- name: GetChirpByID :one
SELECT * FROM chirps WHERE id = $1;

-- name: DeleteChirps :exec
DELETE FROM chirps;


-- name: DeleteChirpsByChirpID :exec
DELETE FROM chirps WHERE id = $1;