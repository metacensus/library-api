package storetest

import (
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
)

var listCredentialsCases = []storeCase{
	{
		name:    "lists the sign-up credential and the user handle",
		promise: "ListCredentials returns the passkey credential of every key userID's account holds and has not revoked, with the user handle CreateAccount kept",
		given:   []step{adaEnrolled},
		call:    listAdasCredentials,
		then:    []step{listsAdasSignUpCredentialOnly},
	},
	{
		name:    "enrolled keys follow, oldest first",
		promise: "the sign-up key's first, then each key EnrollKey bound, oldest first.",
		given:   []step{adaEnrolled, deviceKeyEnrolled, secondDeviceKeyEnrolled},
		call:    listAdasCredentials,
		then:    []step{listsAdasThreeCredentialsInOrder},
	},
	{
		name:    "not another account's credentials",
		promise: "ListCredentials returns the passkey credential of every key userID's account holds",
		given:   []step{adaEnrolled, bobEnrolled, deviceKeyEnrolled},
		call:    listBobsCredentials,
		then:    []step{listsBobsSignUpCredentialOnly},
	},
	{
		name:    "no such user",
		promise: "NotFound if no user has the id.",
		given:   []step{adaDrafted},
		call:    listAdasCredentials,
		want:    store.NotFound,
	},
	{
		name:    "a revoked enrolled key is left out",
		promise: "every key userID's account holds and has not revoked",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked},
		call:    listAdasCredentials,
		then:    []step{listsAdasSignUpAndSecondDeviceCredentials},
	},
	{
		name:    "a revoked sign-up key is left out",
		promise: "every key userID's account holds and has not revoked",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, signUpKeyRevokedByDevice},
		call:    listAdasCredentials,
		then:    []step{listsAdasTwoDeviceCredentials},
	},
}

func listAdasCredentials(sc *scene) (err error) {
	sc.got, err = sc.s.ListCredentials(sc.ctx, sc.ada.user.GetId())
	return err
}

func listBobsCredentials(sc *scene) (err error) {
	sc.got, err = sc.s.ListCredentials(sc.ctx, sc.bob.user.GetId())
	return err
}

func listsAdasSignUpCredentialOnly(sc *scene) {
	assertRecord(sc, sc.got, credentials(sc.ada, signUpCredential(sc.ada)))
}

func listsBobsSignUpCredentialOnly(sc *scene) {
	assertRecord(sc, sc.got, credentials(sc.bob, signUpCredential(sc.bob)))
}

func listsAdasSignUpAndSecondDeviceCredentials(sc *scene) {
	assertRecord(sc, sc.got, credentials(sc.ada, signUpCredential(sc.ada), keyCredential(sc, sc.secondKey)))
}

func listsAdasTwoDeviceCredentials(sc *scene) {
	assertRecord(sc, sc.got, credentials(sc.ada, keyCredential(sc, sc.storedKey), keyCredential(sc, sc.secondKey)))
}

func signUpKeyRevokedByDevice(sc *scene) {
	revocationOfSignUpKeyByDevice(sc)
	sc.must(adaRevokes(sc), "revoke Ada's sign-up key")
}

func listsAdasThreeCredentialsInOrder(sc *scene) {
	assertRecord(sc, sc.got, credentials(sc.ada, signUpCredential(sc.ada), keyCredential(sc, sc.storedKey), keyCredential(sc, sc.secondKey)))
}

// credentials is the list p's account answers with items.
func credentials(p *participant, items ...*v1.Credential) *v1.CredentialList {
	return &v1.CredentialList{Items: items, UserHandle: p.userHandle}
}

func signUpCredential(p *participant) *v1.Credential {
	return &v1.Credential{CredentialId: p.credentialID, KeyId: p.keyID}
}

// keyCredential is the credential of the key record k enrolled.
func keyCredential(sc *scene, k *v1.KeySigned) *v1.Credential {
	sc.t.Helper()
	pub, err := signing.DecodePublicKey(k.GetContent().GetPublicKey())
	sc.must(err, "decode the enrolled key")
	keyID, err := signing.KeyID(pub)
	sc.must(err, "thumbprint the enrolled key")
	return &v1.Credential{CredentialId: k.GetContent().GetCredentialId(), KeyId: keyID}
}
