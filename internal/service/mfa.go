package service

import (
	"context"
	"errors"
	"gopensieve/internal/apperr"

	"gopensieve/internal/auth"
	"gopensieve/internal/store"
)

// MFAStatus is the second-factor state of an account.
type MFAStatus struct {
	Enabled       bool
	Required      bool
	RecoveryCodes int
}

// mfaRequired applies MFA_REQUIRED to an account (docs/en/security.md).
func (s *Service) mfaRequired(u *store.User) bool {
	switch s.opt.MFARequired {
	case "all":
		return true
	case "admins":
		return u.InstanceRole == "admin"
	}
	return false
}

// MFAStatus returns the MFA state of a user.
func (s *Service) MFAStatus(ctx context.Context, userID string) (MFAStatus, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil {
		return MFAStatus{}, ErrNotFound
	}
	st := MFAStatus{Required: s.mfaRequired(u)}
	if m, err := s.st.UserMFA(ctx, userID); err == nil && m.Enabled {
		st.Enabled = true
		st.RecoveryCodes, _ = s.st.RecoveryCodesLeft(ctx, userID)
	}
	return st, nil
}

// MFASetup is shown while setting up an authenticator app.
type MFASetup struct {
	URI    string // otpauth:// for the QR code
	Secret string // for manual entry
}

func (s *Service) box() (*auth.SecretBox, error) {
	if s.opt.SecretBox == nil {
		return nil, errors.New("secret key not configured")
	}
	return s.opt.SecretBox, nil
}

// BeginMFASetup creates a new, unconfirmed TOTP secret.
func (s *Service) BeginMFASetup(ctx context.Context, userID string) (*MFASetup, error) {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil {
		return nil, ErrNotFound
	}
	if m, err := s.st.UserMFA(ctx, userID); err == nil && m.Enabled {
		return nil, apperr.New("mfa_active", "two-factor authentication is already active")
	}
	box, err := s.box()
	if err != nil {
		return nil, err
	}
	secret := auth.NewTOTPSecret()
	if err := s.st.SetMFASecret(ctx, userID, box.Seal(secret, "mfa:"+userID)); err != nil {
		return nil, err
	}
	return &MFASetup{URI: auth.TOTPURI(secret, "GoPensieve", u.Email), Secret: auth.TOTPSecretString(secret)}, nil
}

func (s *Service) mfaSecret(ctx context.Context, userID string) ([]byte, *store.MFA, error) {
	m, err := s.st.UserMFA(ctx, userID)
	if err != nil {
		return nil, nil, ErrNotFound
	}
	box, err := s.box()
	if err != nil {
		return nil, nil, err
	}
	secret, err := box.Open(m.SecretEnc, "mfa:"+userID)
	if err != nil {
		return nil, nil, err
	}
	return secret, m, nil
}

func hashCodes(codes []string) []string {
	out := make([]string, len(codes))
	for i, c := range codes {
		out[i] = hashToken(c)
	}
	return out
}

// ConfirmMFASetup activates MFA with a code from the app and returns the
// recovery codes, which are shown exactly once.
func (s *Service) ConfirmMFASetup(ctx context.Context, sess *SessionInfo, code string) ([]string, error) {
	secret, m, err := s.mfaSecret(ctx, sess.UserID)
	if err != nil {
		return nil, apperr.New("mfa_restart", "start the setup again")
	}
	if m.Enabled {
		return nil, apperr.New("mfa_active", "two-factor authentication is already active")
	}
	step, ok := auth.VerifyTOTP(secret, code, s.now())
	if !ok {
		return nil, apperr.New("mfa_code_setup", "the code is not correct; check the time on your device")
	}
	codes := auth.NewRecoveryCodes(10)
	if err := s.st.EnableMFA(ctx, sess.UserID, step, hashCodes(codes)); err != nil {
		return nil, err
	}
	// Other sessions signed in without the second factor end now.
	_ = s.st.RevokeSessions(ctx, sess.UserID, "", sess.TokenHash)
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: sess.UserID, Action: "mfa.enable", Result: "ok"})
	return codes, nil
}

// VerifySecondFactor completes a login with a TOTP or recovery code.
func (s *Service) VerifySecondFactor(ctx context.Context, sess *SessionInfo, code, ip string) error {
	if !sess.MFAPending {
		return nil
	}
	now := s.now()
	if err := s.checkThrottle(ctx, "mfa", sess.UserID, ip); err != nil {
		return err
	}
	secret, _, err := s.mfaSecret(ctx, sess.UserID)
	if err != nil {
		return ErrForbidden
	}
	ok := false
	if step, valid := auth.VerifyTOTP(secret, code, now); valid {
		// Each time step is accepted only once (replay protection).
		ok, err = s.st.AdvanceMFAStep(ctx, sess.UserID, step)
		if err != nil {
			return err
		}
	} else if used, err := s.st.UseRecoveryCode(ctx, sess.UserID, hashToken(auth.NormalizeRecoveryCode(code))); err == nil && used {
		ok = true
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: sess.UserID, Action: "mfa.recovery_code", Result: "ok"})
	}
	if !ok {
		s.recordFailure(ctx, "mfa", sess.UserID, ip)
		_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: sess.UserID, Action: "mfa.verify", Result: "failed"})
		return apperr.New("mfa_code", "the code is not correct")
	}
	s.clearFailures(ctx, "mfa", sess.UserID, ip)
	sess.MFAPending = false
	return s.st.SetSessionMFADone(ctx, sess.TokenHash)
}

// RegenerateRecoveryCodes replaces the recovery codes after checking a
// current TOTP code.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID, code string) ([]string, error) {
	secret, m, err := s.mfaSecret(ctx, userID)
	if err != nil || !m.Enabled {
		return nil, apperr.New("mfa_inactive", "two-factor authentication is not active")
	}
	step, valid := auth.VerifyTOTP(secret, code, s.now())
	if !valid {
		return nil, apperr.New("mfa_code", "the code is not correct")
	}
	if ok, err := s.st.AdvanceMFAStep(ctx, userID, step); err != nil || !ok {
		return nil, apperr.New("mfa_code_used", "this code was already used; wait for the next one")
	}
	codes := auth.NewRecoveryCodes(10)
	if err := s.st.ReplaceRecoveryCodes(ctx, userID, hashCodes(codes)); err != nil {
		return nil, err
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "mfa.recovery_codes", Result: "ok"})
	return codes, nil
}

// DisableMFA turns MFA off after checking the password; not allowed when
// MFA is required for the account.
func (s *Service) DisableMFA(ctx context.Context, userID, password string) error {
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil {
		return ErrNotFound
	}
	if s.mfaRequired(u) {
		return ErrForbidden
	}
	if auth.Verify(password, u.PasswordHash) != nil {
		return apperr.New("password_wrong", "the password is not correct")
	}
	if err := s.st.DeleteMFA(ctx, userID); err != nil {
		return err
	}
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: userID, Action: "mfa.disable", Result: "ok"})
	return nil
}

// AdminResetMFA removes MFA of an account after an identity check outside
// the system; all sessions and grants of the account end (docs/en/security.md).
func (s *Service) AdminResetMFA(ctx context.Context, adminID, userID string) error {
	admin, err := s.st.UserByID(ctx, s.st.DB.R, adminID)
	if err != nil || admin.InstanceRole != "admin" || admin.Status != "active" {
		return ErrForbidden
	}
	if adminID == userID {
		return apperr.New("mfa_reset_self", "ask another administrator to reset your own second factor")
	}
	u, err := s.st.UserByID(ctx, s.st.DB.R, userID)
	if err != nil {
		return ErrNotFound
	}
	if err := s.st.DeleteMFA(ctx, userID); err != nil {
		return err
	}
	s.revokeAllAccess(ctx, userID)
	_ = s.notify(ctx, "mfa_reset", u.Email, u.Locale, map[string]string{"name": u.Name})
	_ = s.st.Audit(ctx, s.st.DB.W, store.AuditEntry{UserID: adminID, Action: "mfa.admin_reset", Target: userID, Result: "ok"})
	return nil
}
