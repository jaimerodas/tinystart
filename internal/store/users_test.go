package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestCreateUserNormalizesEmail(t *testing.T) {
	tests := []struct {
		name  string
		given string
		want  string
	}{
		{"strips surrounding space", "  test@example.com  ", "test@example.com"},
		{"downcases", "TEST@EXAMPLE.COM", "test@example.com"},
		{"both at once", "  TEST@Example.COM ", "test@example.com"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t)

			user, err := db.CreateUser(t.Context(), test.given, "password123")
			if err != nil {
				t.Fatalf("CreateUser: %v", err)
			}
			if user.Email != test.want {
				t.Errorf("email = %q, want %q", user.Email, test.want)
			}
		})
	}
}

func TestCreateUserValidations(t *testing.T) {
	tests := []struct {
		name     string
		email    string
		password string
		want     []string
	}{
		{"no email", "", "password123", []string{"Email can't be blank"}},
		{"blank email", "   ", "password123", []string{"Email can't be blank"}},
		{"no password", "test@example.com", "", []string{"Password can't be blank"}},
		{"neither", "", "", []string{"Password can't be blank", "Email can't be blank"}},
		{"password past 72 bytes", "test@example.com", strings.Repeat("a", 73),
			[]string{"Password is too long (maximum is 72 characters)"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t)

			_, err := db.CreateUser(t.Context(), test.email, test.password)
			assertInvalid(t, err, test.want...)
		})
	}
}

// There is nobody to approve the first account, and an install with no way in
// is not an install.
func TestCreateUserBootstrapsTheFirstUser(t *testing.T) {
	db := newTestDB(t)

	first, err := db.CreateUser(t.Context(), "first@example.com", "password123")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if !first.Approved || !first.Admin {
		t.Errorf("first user approved=%v admin=%v, want both true", first.Approved, first.Admin)
	}
}

// After the first user, people get in by invitation only. The refusal comes
// before validation, so a closed sign-up says the same thing whatever was
// typed.
func TestCreateUserRefusesOnceAnyoneExists(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "first@example.com")

	for _, email := range []string{"second@example.com", "first@example.com", ""} {
		if _, err := db.CreateUser(t.Context(), email, "password123"); !errors.Is(err, ErrConflict) {
			t.Errorf("CreateUser(%q) = %v, want ErrConflict", email, err)
		}
	}
	if _, err := db.UserByEmail(t.Context(), "second@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("UserByEmail after the refusal = %v, want ErrNotFound", err)
	}
}

// An invited user has a row but no password yet. Nothing can sign in as them
// until they accept, not even an empty password.
func TestInviteUser(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "admin@example.com")

	invited, err := db.InviteUser(t.Context(), "  New@Example.com ")
	if err != nil {
		t.Fatalf("InviteUser: %v", err)
	}
	if invited.Email != "new@example.com" {
		t.Errorf("email = %q, want new@example.com", invited.Email)
	}
	if invited.Approved || invited.Admin || !invited.Invited() {
		t.Errorf("invited user approved=%v admin=%v invited=%v, want false, false, true",
			invited.Approved, invited.Admin, invited.Invited())
	}

	stored, err := db.UserByID(t.Context(), invited.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if !stored.Invited() || stored.Columns != 1 || stored.ColorPreference != "teal" {
		t.Errorf("stored = %+v, want an invited user with the defaults", stored)
	}

	// The refusal takes a full bcrypt hash at cost 12, like any other wrong
	// password. bcrypt refuses an empty digest in microseconds, and that
	// difference tells a stopwatch who has an open invitation. A lower bound
	// only, so a slow machine cannot make this fail.
	start := time.Now()
	_, err = db.Authenticate(t.Context(), "new@example.com", "")
	assertNotFound(t, err)
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond {
		t.Errorf("refusing an invited user took %v, want the time of a cost-12 hash", elapsed)
	}
}

func TestInviteUserValidations(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "taken@example.com")

	for _, test := range []struct {
		email string
		want  string
	}{
		{"", "Email can't be blank"},
		{"   ", "Email can't be blank"},
		{"taken@example.com", "Email has already been taken"},
		{" TAKEN@example.com", "Email has already been taken"},
	} {
		_, err := db.InviteUser(t.Context(), test.email)
		assertInvalid(t, err, test.want)
	}
}

// Accepting sets the password and approves the account in one write.
func TestAcceptInvitation(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "admin@example.com")
	invited, err := db.InviteUser(t.Context(), "new@example.com")
	if err != nil {
		t.Fatalf("InviteUser: %v", err)
	}

	accepted, err := db.AcceptInvitation(t.Context(), invited.ID, "newpassword")
	if err != nil {
		t.Fatalf("AcceptInvitation: %v", err)
	}
	if !accepted.Approved || accepted.Invited() || accepted.Admin {
		t.Errorf("accepted approved=%v invited=%v admin=%v, want true, false, false",
			accepted.Approved, accepted.Invited(), accepted.Admin)
	}
	if _, err := db.Authenticate(t.Context(), "new@example.com", "newpassword"); err != nil {
		t.Errorf("the new password does not work: %v", err)
	}
}

// A refused password leaves the invitation open, so the same link still works.
func TestAcceptInvitationValidatesThePassword(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "admin@example.com")
	invited, err := db.InviteUser(t.Context(), "new@example.com")
	if err != nil {
		t.Fatalf("InviteUser: %v", err)
	}

	_, err = db.AcceptInvitation(t.Context(), invited.ID, "")
	assertInvalid(t, err, "Password can't be blank")

	stored, err := db.UserByID(t.Context(), invited.ID)
	if err != nil || !stored.Invited() || stored.Approved {
		t.Errorf("after the refusal = %+v, %v; want still invited", stored, err)
	}
}

// Only an open invitation can be accepted. A second accept finds nothing, and
// a blocked user, who has a password, can never use this to unblock
// themselves.
func TestAcceptInvitationRefusesAnyoneWithAPassword(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "admin@example.com")
	blocked := newUser(t, db, "blocked@example.com")
	invited, err := db.InviteUser(t.Context(), "new@example.com")
	if err != nil {
		t.Fatalf("InviteUser: %v", err)
	}
	if _, err := db.AcceptInvitation(t.Context(), invited.ID, "first"); err != nil {
		t.Fatalf("AcceptInvitation: %v", err)
	}

	_, err = db.AcceptInvitation(t.Context(), invited.ID, "second")
	assertNotFound(t, err)
	_, err = db.AcceptInvitation(t.Context(), blocked.ID, "letmein")
	assertNotFound(t, err)
	_, err = db.AcceptInvitation(t.Context(), 9999, "letmein")
	assertNotFound(t, err)

	if _, err := db.Authenticate(t.Context(), "new@example.com", "first"); err != nil {
		t.Errorf("the first password stopped working: %v", err)
	}
	stored, err := db.UserByID(t.Context(), blocked.ID)
	if err != nil || stored.Approved {
		t.Errorf("blocked user after the refusal = %+v, %v; want still blocked", stored, err)
	}
	if _, err := db.Authenticate(t.Context(), "blocked@example.com", "letmein"); err == nil {
		t.Error("the refused accept changed the blocked user's password")
	}
}

// One column, not three: a new grid is empty, and empty columns read as broken.
func TestCreateUserDefaults(t *testing.T) {
	db := newTestDB(t)

	user, err := db.CreateUser(t.Context(), "test@example.com", "password123")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	stored, err := db.UserByID(t.Context(), user.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if stored.ThemePreference != "system" {
		t.Errorf("theme = %q, want system", stored.ThemePreference)
	}
	if stored.ColorPreference != "teal" {
		t.Errorf("color = %q, want teal", stored.ColorPreference)
	}
	if stored.Columns != 1 {
		t.Errorf("columns = %d, want 1", stored.Columns)
	}
	if stored.SearchEngine != "duckduckgo" {
		t.Errorf("search engine = %q, want duckduckgo", stored.SearchEngine)
	}
	if stored.FontPreference != "geist" {
		t.Errorf("font = %q, want geist", stored.FontPreference)
	}
	if stored.PasswordDigest == "password123" || stored.PasswordDigest == "" {
		t.Errorf("password_digest = %q, want a hash", stored.PasswordDigest)
	}
}

func TestAuthenticate(t *testing.T) {
	db := newTestDB(t)
	user := newUser(t, db, "test@example.com")

	found, err := db.Authenticate(t.Context(), "test@example.com", "password123")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if found.ID != user.ID {
		t.Errorf("id = %d, want %d", found.ID, user.ID)
	}

	// Capitalisation is not a different account.
	if _, err := db.Authenticate(t.Context(), "TEST@example.com", "password123"); err != nil {
		t.Errorf("Authenticate with a capitalised email: %v", err)
	}

	// A wrong password and an unknown address give the same answer. This way,
	// nobody can use a sign-in form to find out who has an account here.
	_, err = db.Authenticate(t.Context(), "test@example.com", "wrongpassword")
	assertNotFound(t, err)

	_, err = db.Authenticate(t.Context(), "nobody@example.com", "password123")
	assertNotFound(t, err)
}

// The Ruby side made the digest below, at the cost Rails uses:
//
//	bundle exec ruby -rbcrypt -e 'puts BCrypt::Password.create("password123", cost: 12)'
//
// Every password in production is one of these. If Go cannot make sure that
// they are correct, nobody can sign in after the cutover.
func TestAuthenticateAcceptsADigestRailsMade(t *testing.T) {
	const railsDigest = "$2a$12$EtqmeoUoVPpd432xuXr.1u1dG9BK5oqEVVXpHUxZfLDb5VQG1leBe"

	db := newTestDB(t)
	user := newUser(t, db, "test@example.com")
	if _, err := db.sql.ExecContext(t.Context(),
		`UPDATE users SET password_digest = ? WHERE id = ?`, railsDigest, user.ID); err != nil {
		t.Fatalf("planting the Rails digest: %v", err)
	}

	if _, err := db.Authenticate(t.Context(), "test@example.com", "password123"); err != nil {
		t.Fatalf("Authenticate against a Rails digest: %v", err)
	}
	if _, err := db.Authenticate(t.Context(), "test@example.com", "wrongpassword"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for the wrong password, got %v", err)
	}
}

// The other direction: a digest written here has to match the ones Rails
// left in the database, prefix and cost alike. One digest format, whoever
// wrote the row.
func TestCreateUserHashesAtRailsCost(t *testing.T) {
	bcryptCost = railsBcryptCost
	t.Cleanup(func() { bcryptCost = bcrypt.MinCost })

	db := newTestDB(t)
	user, err := db.CreateUser(t.Context(), "test@example.com", "password123")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	if !strings.HasPrefix(user.PasswordDigest, "$2a$12$") {
		t.Errorf("digest = %q, want a $2a$12$ digest like BCrypt::Password.create makes",
			user.PasswordDigest)
	}
}

func TestUpdatePreferences(t *testing.T) {
	tests := []struct {
		name         string
		theme        string
		color        string
		searchEngine string
		font         string
		want         []string
	}{
		{"a theme it does not know", "neon", "teal", "duckduckgo", "geist", []string{"Theme preference neon is not a valid theme"}},
		{"a colour it does not know", "dark", "chartreuse", "duckduckgo", "geist", []string{"Color preference chartreuse is not a valid color"}},
		// Grey left the palette and everyone holding it was migrated to teal.
		// Nothing can put it back.
		{"grey, which left the palette", "dark", "gray", "duckduckgo", "geist", []string{"Color preference gray is not a valid color"}},
		{"a search engine it does not know", "dark", "teal", "bing", "geist", []string{"Search engine bing is not a valid search engine"}},
		// SN Pro was the only typeface before the setting existed. Nothing can
		// pick it now.
		{"a font it does not know", "dark", "teal", "duckduckgo", "sn-pro", []string{"Font preference sn-pro is not a valid font"}},
		{"all four wrong", "neon", "gray", "bing", "sn-pro", []string{
			"Theme preference neon is not a valid theme",
			"Color preference gray is not a valid color",
			"Search engine bing is not a valid search engine",
			"Font preference sn-pro is not a valid font",
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t)
			user := newUser(t, db, "test@example.com")

			err := db.UpdatePreferences(t.Context(), user.ID, test.theme, test.color, test.searchEngine, test.font)
			assertInvalid(t, err, test.want...)
		})
	}

	t.Run("every listed theme, colour, search engine and font is accepted", func(t *testing.T) {
		db := newTestDB(t)
		user := newUser(t, db, "test@example.com")

		for _, theme := range ValidThemes {
			for _, color := range ValidColors {
				for _, engine := range ValidSearchEngines {
					for _, font := range ValidFonts {
						if err := db.UpdatePreferences(t.Context(), user.ID, theme, color, engine, font); err != nil {
							t.Fatalf("UpdatePreferences(%q, %q, %q, %q): %v", theme, color, engine, font, err)
						}
					}
				}
			}
		}

		stored, err := db.UserByID(t.Context(), user.ID)
		if err != nil {
			t.Fatalf("UserByID: %v", err)
		}
		if stored.ThemePreference != "dark" || stored.ColorPreference != "pink" ||
			stored.SearchEngine != "kagi" || stored.FontPreference != "literata" {
			t.Errorf("stored %q/%q/%q/%q, want dark/pink/kagi/literata",
				stored.ThemePreference, stored.ColorPreference, stored.SearchEngine, stored.FontPreference)
		}
	})
}

func TestUpdateColumnsBounds(t *testing.T) {
	tests := []struct {
		name    string
		columns int
		want    string
	}{
		{"zero", 0, "Columns must be greater than 0"},
		{"negative", -1, "Columns must be greater than 0"},
		{"past six", 7, "Columns must be less than or equal to 6"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t)
			user := newUser(t, db, "test@example.com")

			assertInvalid(t, db.UpdateColumns(t.Context(), user.ID, test.columns), test.want)
		})
	}
}

// Narrowing used to hide any group past the new limit. It vanished from the
// start page and from the editor both, so its move and delete controls were
// unreachable. Its tiles carried on showing up in the command bar.
func TestUpdateColumnsRefusesToStrandAGroup(t *testing.T) {
	t.Run("names the one group it would hide", func(t *testing.T) {
		db := newTestDB(t)
		user := newUser(t, db, "test@example.com")
		newGroup(t, db, user.ID, "Reading", 3)

		err := db.UpdateColumns(t.Context(), user.ID, 2)
		assertInvalid(t, err,
			`Columns can't be fewer than 3 — that would hide "Reading". Move them first.`)
	})

	t.Run("names every group it would hide, in column order", func(t *testing.T) {
		db := newTestDB(t)
		user := newUser(t, db, "test@example.com")
		newGroup(t, db, user.ID, "Reading", 3)
		newGroup(t, db, user.ID, "Work", 2)

		err := db.UpdateColumns(t.Context(), user.ID, 1)
		assertInvalid(t, err,
			`Columns can't be fewer than 3 — that would hide "Work" and "Reading". Move them first.`)
	})

	t.Run("allows a shrink that strands nothing", func(t *testing.T) {
		db := newTestDB(t)
		user := newUser(t, db, "test@example.com")
		newGroup(t, db, user.ID, "Reading", 1)

		if err := db.UpdateColumns(t.Context(), user.ID, 1); err != nil {
			t.Fatalf("UpdateColumns: %v", err)
		}
	})

	t.Run("allows widening whatever the groups look like", func(t *testing.T) {
		db := newTestDB(t)
		user := newUser(t, db, "test@example.com")
		newGroup(t, db, user.ID, "Reading", 3)

		if err := db.UpdateColumns(t.Context(), user.ID, 6); err != nil {
			t.Fatalf("UpdateColumns: %v", err)
		}
	})

	// The check costs a query, so it must not run when the width is unchanged.
	t.Run("leaves a rewrite of the same count alone", func(t *testing.T) {
		db := newTestDB(t)
		user := newUser(t, db, "test@example.com")
		newGroup(t, db, user.ID, "Reading", 3)

		if err := db.UpdateColumns(t.Context(), user.ID, 3); err != nil {
			t.Fatalf("UpdateColumns: %v", err)
		}
	})
}

func TestUpdatePassword(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		next     string
		want     string
	}{
		{"no current password", "", "newpassword", "Existing password can't be blank"},
		{"the wrong current password", "wrongpass", "newpassword", "Existing password is incorrect"},
		{"a new password of six", "password123", "abcdef", "New password has to be longer"},
		{"an empty new password", "password123", "", "New password has to be longer"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t)
			user := newUser(t, db, "test@example.com")

			err := db.UpdatePassword(t.Context(), user.ID, test.existing, test.next)
			assertInvalid(t, err, test.want)

			// Nothing changed on the way to being refused.
			if _, err := db.Authenticate(t.Context(), user.Email, "password123"); err != nil {
				t.Errorf("the old password stopped working: %v", err)
			}
		})
	}

	t.Run("changes it", func(t *testing.T) {
		db := newTestDB(t)
		user := newUser(t, db, "test@example.com")

		if err := db.UpdatePassword(t.Context(), user.ID, "password123", "newpassword"); err != nil {
			t.Fatalf("UpdatePassword: %v", err)
		}

		if _, err := db.Authenticate(t.Context(), user.Email, "newpassword"); err != nil {
			t.Errorf("the new password does not work: %v", err)
		}
		if _, err := db.Authenticate(t.Context(), user.Email, "password123"); !errors.Is(err, ErrNotFound) {
			t.Errorf("the old password still works")
		}
	})
}

// The reset-by-email flow lands here: possession of the mailbox is the proof,
// so there is no current password to ask for.
func TestResetPassword(t *testing.T) {
	db := newTestDB(t)
	user := newUser(t, db, "test@example.com")

	// No "has to be longer" here: PasswordsController#update was a plain save,
	// so only has_secure_password's own validations ever ran on this path.
	if err := db.ResetPassword(t.Context(), user.ID, "short"); err != nil {
		t.Fatalf("ResetPassword with a short password: %v", err)
	}
	assertInvalid(t, db.ResetPassword(t.Context(), user.ID, ""), "Password can't be blank")

	if err := db.ResetPassword(t.Context(), user.ID, "newpassword"); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if _, err := db.Authenticate(t.Context(), user.Email, "newpassword"); err != nil {
		t.Errorf("the new password does not work: %v", err)
	}
}

// Someone resets a password when they lose it, or when they think that
// somebody else has it. So a reset signs them out everywhere. The sessions of
// other users stay.
func TestResetPasswordEndsTheUsersSessions(t *testing.T) {
	db := newTestDB(t)
	first := newUser(t, db, "first@example.com")
	second := newUser(t, db, "second@example.com")
	theirs, err := db.CreateSession(t.Context(), second.ID, "Test Agent", "127.0.0.1", time.Time{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	others, err := db.CreateSession(t.Context(), first.ID, "Test Agent", "127.0.0.1", time.Time{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := db.ResetPassword(t.Context(), second.ID, "newpassword"); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	_, err = db.ActiveSession(t.Context(), theirs.ID)
	assertNotFound(t, err)
	if _, err := db.ActiveSession(t.Context(), others.ID); err != nil {
		t.Errorf("another user's session: %v", err)
	}
}

func TestToggleApproved(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "first@example.com")
	second := newUser(t, db, "second@example.com")

	if second.Approved {
		t.Fatalf("the second user should not arrive approved")
	}

	approved, err := db.ToggleApproved(t.Context(), second.ID)
	if err != nil {
		t.Fatalf("ToggleApproved: %v", err)
	}
	if !approved.Approved {
		t.Errorf("approved = false after the first toggle")
	}

	again, err := db.ToggleApproved(t.Context(), second.ID)
	if err != nil {
		t.Fatalf("ToggleApproved: %v", err)
	}
	if again.Approved {
		t.Errorf("approved = true after the second toggle")
	}
}

// The admin list draws no toggle for an approved admin, and the store refuses
// one too. A request made by hand then cannot block the only account that can
// unblock anyone.
func TestToggleApprovedRefusesAnApprovedAdmin(t *testing.T) {
	db := newTestDB(t)
	admin := newUser(t, db, "admin@example.com")

	_, err := db.ToggleApproved(t.Context(), admin.ID)
	assertNotFound(t, err)

	reloaded, err := db.UserByID(t.Context(), admin.ID)
	if err != nil || !reloaded.Approved {
		t.Errorf("the admin after the refusal = %+v, %v; want still approved", reloaded, err)
	}
}

// Unblocking an open invitation makes an approved account with no password.
// The admin list draws no toggle for it, and the store refuses one too.
func TestToggleApprovedRefusesAnInvitedUser(t *testing.T) {
	db := newTestDB(t)
	newUser(t, db, "admin@example.com")
	invited, err := db.InviteUser(t.Context(), "new@example.com")
	if err != nil {
		t.Fatalf("InviteUser: %v", err)
	}

	_, err = db.ToggleApproved(t.Context(), invited.ID)
	assertNotFound(t, err)
}

// A block signs the user out everywhere. Approval again does not bring the
// old sessions back. The sessions of other users stay.
func TestBlockingEndsTheUsersSessions(t *testing.T) {
	db := newTestDB(t)
	first := newUser(t, db, "first@example.com")
	second := newUser(t, db, "second@example.com")
	if _, err := db.ToggleApproved(t.Context(), second.ID); err != nil {
		t.Fatalf("approving: %v", err)
	}
	theirs, err := db.CreateSession(t.Context(), second.ID, "Test Agent", "127.0.0.1", time.Time{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	others, err := db.CreateSession(t.Context(), first.ID, "Test Agent", "127.0.0.1", time.Time{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if _, err := db.ToggleApproved(t.Context(), second.ID); err != nil {
		t.Fatalf("blocking: %v", err)
	}
	if _, err := db.ToggleApproved(t.Context(), second.ID); err != nil {
		t.Fatalf("approving again: %v", err)
	}

	_, err = db.ActiveSession(t.Context(), theirs.ID)
	assertNotFound(t, err)
	if _, err := db.ActiveSession(t.Context(), others.ID); err != nil {
		t.Errorf("another user's session: %v", err)
	}
}

// The foreign keys are on, so DeleteUser fails if it leaves a group, a
// session or a connection. Its success is the proof that they are gone.
func TestDeleteUserTakesEverythingTheyOwn(t *testing.T) {
	db := newTestDB(t)
	keep := newUser(t, db, "first@example.com")
	gone := newUser(t, db, "second@example.com")
	for _, user := range []*User{keep, gone} {
		group := newGroup(t, db, user.ID, "Work", 1)
		newItem(t, db, user.ID, group.ID, "Mail", "https://mail.example.com")
		if _, err := db.CreateSession(t.Context(), user.ID, "Test Agent", "127.0.0.1", time.Time{}); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := db.ReplaceConnection(t.Context(), user.ID, "https://links.example.com", "token", "read", time.Time{}); err != nil {
			t.Fatalf("ReplaceConnection: %v", err)
		}
		if err := db.SaveUserFavicon(t.Context(), user.ID, "mail.example.com", []byte("an icon")); err != nil {
			t.Fatalf("SaveUserFavicon: %v", err)
		}
	}

	if err := db.DeleteUser(t.Context(), gone.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	_, err := db.UserByID(t.Context(), gone.ID)
	assertNotFound(t, err)
	groups, err := db.GroupsInColumn(t.Context(), keep.ID, 1)
	if err != nil || len(groups) != 1 {
		t.Fatalf("the other user's groups = %v, %v; want one", groups, err)
	}
	items, err := db.ItemsInGroup(t.Context(), groups[0].ID)
	if err != nil || len(items) != 1 {
		t.Errorf("the other user's items = %v, %v; want one", items, err)
	}
	if _, err := db.ConnectionForUser(t.Context(), keep.ID); err != nil {
		t.Errorf("the other user's connection: %v", err)
	}
	if _, err := db.UserFavicon(t.Context(), keep.ID, "mail.example.com"); err != nil {
		t.Errorf("the other user's icon: %v", err)
	}
}

// Only a blocked account that is not an admin can go. Anything else answers
// ErrNotFound, the same as an id that addresses nobody.
func TestDeleteUserRefusesApprovedUsersAndAdmins(t *testing.T) {
	db := newTestDB(t)
	admin := newUser(t, db, "admin@example.com")
	approved := newUser(t, db, "approved@example.com")
	if _, err := db.ToggleApproved(t.Context(), approved.ID); err != nil {
		t.Fatalf("approving: %v", err)
	}

	for _, user := range []*User{admin, approved} {
		assertNotFound(t, db.DeleteUser(t.Context(), user.ID))
		if _, err := db.UserByID(t.Context(), user.ID); err != nil {
			t.Errorf("%s: %v", user.Email, err)
		}
	}
	assertNotFound(t, db.DeleteUser(t.Context(), 9999))
}

func TestAnyUsersAndAllUsers(t *testing.T) {
	db := newTestDB(t)

	any, err := db.AnyUsers(t.Context())
	if err != nil {
		t.Fatalf("AnyUsers: %v", err)
	}
	if any {
		t.Errorf("AnyUsers = true on an empty database")
	}

	newUser(t, db, "first@example.com")
	newUser(t, db, "second@example.com")

	any, err = db.AnyUsers(t.Context())
	if err != nil {
		t.Fatalf("AnyUsers: %v", err)
	}
	if !any {
		t.Errorf("AnyUsers = false with two users")
	}

	users, err := db.AllUsers(t.Context())
	if err != nil {
		t.Fatalf("AllUsers: %v", err)
	}
	emails := make([]string, len(users))
	for i, user := range users {
		emails[i] = user.Email
	}
	assertEqualStrings(t, emails, []string{"second@example.com", "first@example.com"})
}

func TestUserLookupsMiss(t *testing.T) {
	db := newTestDB(t)

	_, err := db.UserByID(t.Context(), 404)
	assertNotFound(t, err)

	_, err = db.UserByEmail(t.Context(), "nobody@example.com")
	assertNotFound(t, err)
}

func TestToSentence(t *testing.T) {
	tests := []struct {
		given []string
		want  string
	}{
		{nil, ""},
		{[]string{"one"}, "one"},
		{[]string{"one", "two"}, "one and two"},
		{[]string{"one", "two", "three"}, "one, two, and three"},
	}

	for _, test := range tests {
		if got := toSentence(test.given); got != test.want {
			t.Errorf("toSentence(%q) = %q, want %q", test.given, got, test.want)
		}
	}
}
