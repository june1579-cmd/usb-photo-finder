//! 비밀을 두는 곳. Windows 에서는 자격 증명 관리자이고, Windows 사용자 계정마다 따로다.

use isideload::util::{fs_storage::FsStorage, keyring_storage::KeyringStorage, storage::SideloadingStorage};
use rootcause::Report;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::sync::Arc;

use crate::fail::{Done, Fail};

/// 이름 앞에 붙이는 말이 있는 서랍 하나
#[derive(Clone)]
pub struct Vault {
    base: Arc<dyn SideloadingStorage>,
    head: String,
}

impl Vault {
    pub fn own() -> Self {
        Self::named("MoveBox")
    }

    fn named(service: &str) -> Self {
        #[cfg(any(debug_assertions, not(windows)))]
        if let Ok(dir) = std::env::var("MOVEBOX_SIGNER_STORE") {
            return Vault { base: Arc::new(FsStorage::new(std::path::Path::new(&dir).join(service))), head: String::new() };
        }
        let _ = FsStorage::new;
        Vault { base: Arc::new(KeyringStorage::new(service.into())), head: String::new() }
    }

    pub fn drawer(&self, name: &str) -> Self {
        Vault { base: self.base.clone(), head: format!("{}{name}.", self.head) }
    }

    /// 긴 것은 나누어 둔다. Windows 는 하나에 2560 바이트까지만 받는다.
    fn put(&self, key: &str, data: &[u8]) -> Result<(), Report> {
        let parts: Vec<_> = data.chunks(2000).collect();
        for (i, p) in parts.iter().enumerate() {
            self.store_data(&format!("{key}.{i}"), p)?;
        }
        self.store_data(key, parts.len().to_string().as_bytes())
    }

    fn take(&self, key: &str) -> Result<Option<Vec<u8>>, Report> {
        let Some(n) = self.retrieve_data(key)?.and_then(|n| String::from_utf8(n).ok()?.parse::<usize>().ok()) else { return Ok(None) };
        let mut out = Vec::new();
        for i in 0..n {
            let Some(p) = self.retrieve_data(&format!("{key}.{i}"))? else { return Ok(None) };
            out.extend(p);
        }
        Ok(Some(out))
    }

    fn drop(&self, key: &str) -> Result<(), Report> {
        let n = self.retrieve_data(key)?.and_then(|n| String::from_utf8(n).ok()?.parse::<usize>().ok()).unwrap_or(0);
        for i in 0..n {
            self.delete(&format!("{key}.{i}"))?;
        }
        self.delete(key).map(|_| ())
    }
}

impl SideloadingStorage for Vault {
    fn store(&self, key: &str, value: &str) -> Result<(), Report> {
        self.base.store(&format!("{}{key}", self.head), value)
    }
    fn retrieve(&self, key: &str) -> Result<Option<String>, Report> {
        self.base.retrieve(&format!("{}{key}", self.head))
    }
    fn delete(&self, key: &str) -> Result<bool, Report> {
        self.base.delete(&format!("{}{key}", self.head))
    }
    fn store_data(&self, key: &str, value: &[u8]) -> Result<(), Report> {
        self.base.store_data(&format!("{}{key}", self.head), value)
    }
    fn retrieve_data(&self, key: &str) -> Result<Option<Vec<u8>>, Report> {
        self.base.retrieve_data(&format!("{}{key}", self.head))
    }
}

/// 진짜 서랍에 긴 것을 넣고, 꺼내 견주고, 지운다(시험용)
pub fn trial() -> Done<()> {
    let (v, data) = (Vault::own().drawer("trial"), (0..9001u32).map(|i| (i * 7 % 251) as u8).collect::<Vec<_>>());
    v.put("x", &data)?;
    let same = v.take("x")?.is_some_and(|d| d == data);
    v.drop("x")?;
    if same && v.take("x")?.is_none() { Ok(()) } else { Err(Fail::new("other", "넣은 것과 꺼낸 것이 다름")) }
}

/// 로그인해 둔 것. 암호는 들어 있지 않다.
#[derive(Serialize, Deserialize, Clone)]
pub struct Session {
    pub email: String,
    pub adsid: String,
    pub token: String,
    pub duration: u64,
    pub expiry: u64,
    /// 이 로그인을 만든 확인값 서버의 갈래. 다른 갈래의 서버로는 쓸 수 없다
    pub family: String,
    /// 앱을 서명할 팀
    pub team: String,
}

const SESSION: &str = "session";

impl Session {
    pub fn open() -> Done<Self> {
        let raw = Vault::own().take(SESSION)?.ok_or_else(|| Fail::new("login", "로그인해 둔 계정이 없음"))?;
        serde_json::from_slice(&raw).map_err(|e| Fail::new("login", format!("로그인 기록을 읽지 못함: {e}")))
    }

    pub fn save(&self) -> Done<()> {
        let raw = serde_json::to_vec(self).map_err(|e| Fail::new("other", e.to_string()))?;
        Ok(Vault::own().put(SESSION, &raw)?)
    }

    pub fn forget() -> Done<()> {
        Ok(Vault::own().drop(SESSION)?)
    }

    /// 화면에 보일 이름. 다른 사람이 화면을 보아도 계정을 다 알 수 없게 가린다.
    pub fn shown(&self) -> String {
        match self.email.split_once('@') {
            Some((name, at)) => format!("{}***@{at}", name.chars().take(2).collect::<String>()),
            None => "***".into(),
        }
    }
}

/// 서명 열쇠를 두는 서랍과, 그 열쇠로 만든 인증서의 이름표.
/// iloader 가 이 PC 에 만들어 둔 것이 있으면 이어 쓴다. 무료 계정은 인증서를 몇 개 만들지 못해서, 새로 만들려면 iloader 의 것을 버려야 하고 그러면 iloader 로 넣은 앱들이 열리지 않게 된다.
pub fn keys(email: &str) -> Done<(Vault, &'static str)> {
    let who = hex(&Sha256::digest(email.as_bytes()));
    let (at, from) = (format!("{who}/key"), format!("{who}/from")); // 열쇠의 자리는 라이브러리가 정한 것이다
    let own = Vault::own();
    if own.retrieve_data(&at)?.is_some() {
        let theirs = own.retrieve(&from)?.is_some_and(|f| f == "iloader");
        return Ok((own, if theirs { "iloader" } else { "MoveBox" }));
    }
    if let Ok(Some(key)) = Vault::named("iloader").retrieve_data(&at) {
        own.store_data(&at, &key)?;
        own.store(&from, "iloader")?;
        return Ok((own, "iloader"));
    }
    Ok((own, "MoveBox"))
}

fn hex(b: &[u8]) -> String {
    b.iter().map(|x| format!("{x:02x}")).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps() {
        let dir = std::env::temp_dir().join(format!("signer-{}", std::process::id()));
        // 이 시험 말고는 환경 변수를 건드리지 않는다
        unsafe { std::env::set_var("MOVEBOX_SIGNER_STORE", &dir) };
        assert_eq!(Session::open().err().unwrap().kind, "login");
        let s = Session { email: "seafront@example.com".into(), adsid: "1".into(), token: "가".repeat(3000), duration: 1, expiry: 2, family: "shared".into(), team: "ABCDE12345".into() };
        s.save().unwrap();
        let back = Session::open().unwrap();
        assert_eq!(back.token, s.token);
        assert_eq!(back.shown(), "se***@example.com");
        Session { token: "짧음".into(), ..s }.save().unwrap();
        assert_eq!(Session::open().unwrap().token, "짧음");
        Session::forget().unwrap();
        assert_eq!(Session::open().err().unwrap().kind, "login");

        // iloader 의 열쇠를 이어 쓰고, 다음부터는 제 것으로 안다
        let at = format!("{}/key", hex(&Sha256::digest(b"seafront@example.com")));
        Vault::named("iloader").store_data(&at, b"KEY").unwrap();
        let (v, by) = keys("seafront@example.com").unwrap();
        assert_eq!((v.retrieve_data(&at).unwrap().unwrap(), by), (b"KEY".to_vec(), "iloader"));
        Vault::named("iloader").delete(&at).unwrap();
        assert_eq!(keys("seafront@example.com").unwrap().1, "iloader");
        assert_eq!(keys("other@example.com").unwrap().1, "MoveBox");
        let _ = std::fs::remove_dir_all(dir);
    }
}
