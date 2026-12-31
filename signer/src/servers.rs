//! 확인값(anisette) 서버들. Apple 은 로그인할 때 진짜 Mac 만 만들 수 있는 확인값을 함께 달라고 한다. 공개 서버들이 그것을 대신 만들어 준다.
//! 계정이나 암호는 이 서버들로 가지 않는다. 가는 것은 이 PC 를 위해 만든 번호뿐이다.
//!
//! 같은 갈래의 서버끼리는 같은 번호로 서로를 대신할 수 있다. 하나가 멈추면 다음 것에 묻는다.

use std::{sync::{Arc, atomic::{AtomicUsize, Ordering}}, time::Duration};

use async_trait::async_trait;
use isideload::{
    anisette::{AnisetteClientInfo, AnisetteDataResponse, AnisetteProvider, remote_v3::{ANISETTE_STATE_KEY, RemoteV3AnisetteProvider}},
    auth::grandslam::GrandSlam,
    util::storage::SideloadingStorage,
};
use rootcause::{Report, prelude::*};
use serde_json::{Value, json};
use tokio::time::timeout;

use crate::{fail::Mark, vault::Vault};

pub struct Family {
    pub name: &'static str,
    pub all: &'static [&'static str],
}

/// 앞의 갈래부터 쓴다. 둘째 갈래는 진짜 Mac 하나라서 멈추면 대신할 것이 없다.
pub const FAMILIES: [Family; 2] = [
    Family { name: "shared", all: &["https://ani.iloader.app", "https://ani.stikstore.app", "https://ani.sidestore.zip", "https://ani.npeg.us"] },
    Family { name: "mac", all: &["https://mac-ani.jkcoxson.com"] },
];

pub fn family(name: &str) -> &'static Family {
    FAMILIES.iter().find(|f| f.name == name).unwrap_or(&FAMILIES[0])
}

/// 갈래 하나의 서버들을 하나처럼 쓴다.
pub struct Servers {
    all: Vec<RemoteV3AnisetteProvider>,
    at: AtomicUsize,
    vault: Vault,
    /// 새 번호를 만들어도 되는지. 로그인할 때만 된다. 번호가 바뀌면 해 둔 로그인이 끊기기 때문이다
    make: bool,
}

const PATIENCE: Duration = Duration::from_secs(15);

impl Servers {
    pub fn open(of: &'static Family, make: bool) -> Result<Self, Report> {
        let vault = Vault::own().drawer(of.name);
        let all = of.all.iter().map(|u| RemoteV3AnisetteProvider::new(u, Box::new(vault.clone()), "0".into())).collect::<Result<Vec<_>, _>>()?;
        Ok(Servers { all, at: AtomicUsize::new(0), vault, make })
    }

    /// Apple 이 받아 주지 않는 번호를 버린다.
    pub fn forget(of: &'static Family) {
        let _ = Vault::own().drawer(of.name).delete(ANISETTE_STATE_KEY);
    }

    fn order(&self) -> impl Iterator<Item = usize> + use<> {
        let (at, n) = (self.at.load(Ordering::Relaxed), self.all.len());
        (0..n).map(move |i| (at + i) % n)
    }
}

#[async_trait]
impl AnisetteProvider for Servers {
    async fn get_anisette_data(&self) -> Result<AnisetteDataResponse, Report> {
        let (mut trouble, mut unknown) = (None, 0);
        for i in self.order() {
            match timeout(PATIENCE, self.all[i].get_anisette_data()).await {
                Ok(Ok(AnisetteDataResponse::IncorrectlyProvisioned)) => unknown += 1,
                Ok(Ok(got)) => {
                    self.at.store(i, Ordering::Relaxed);
                    return Ok(got);
                }
                Ok(Err(e)) => trouble = Some(e),
                Err(_) => trouble = Some(report!("{} 이 답하지 않음", self.all[i].url())),
            }
        }
        match trouble {
            Some(e) if unknown == 0 || !self.make => Err(e.context(Mark("net")).into_dynamic()),
            _ if self.make => Ok(AnisetteDataResponse::IncorrectlyProvisioned),
            _ => Err(report!(Mark("login")).into_dynamic()),
        }
    }

    async fn resync(&self, sim: &str) -> Result<AnisetteDataResponse, Report> {
        self.all[self.at.load(Ordering::Relaxed)].resync(sim).await
    }

    async fn get_client_info(&self) -> Result<AnisetteClientInfo, Report> {
        self.all[0].get_client_info().await
    }

    async fn provision(&mut self, gs: &Arc<GrandSlam>, again: bool) -> Result<(), Report> {
        let known = self.vault.retrieve_data(ANISETTE_STATE_KEY)?.is_some();
        if (!known || again) && !self.make {
            return Err(report!(Mark("login")).into_dynamic());
        }
        let mut trouble = None;
        let order: Vec<_> = self.order().collect();
        for i in order {
            match timeout(PATIENCE * 2, self.all[i].provision(gs, again)).await {
                Ok(Ok(())) => {
                    self.at.store(i, Ordering::Relaxed);
                    trouble = None;
                    break;
                }
                Ok(Err(e)) => trouble = Some(e),
                Err(_) => trouble = Some(report!("{} 이 답하지 않음", self.all[i].url())),
            }
        }
        if let Some(e) = trouble {
            return Err(e.context(Mark("net")).into_dynamic());
        }
        for p in &mut self.all { // 나머지도 방금 만든 번호를 쓰게 한다
            p.state = None;
            p.provision(gs, false).await?;
        }
        Ok(())
    }

    fn reset_anisette_state(&self) -> Result<bool, Report> {
        self.vault.delete(ANISETTE_STATE_KEY)
    }
}

trait Named {
    fn url(&self) -> &'static str;
}
impl Named for RemoteV3AnisetteProvider {
    fn url(&self) -> &'static str { "확인값 서버" }
}

/// 서버마다 살아 있는지, 같은 번호로 서로를 대신할 수 있는지 본다.
pub async fn look() -> Value {
    let mut out = vec![];
    for f in &FAMILIES {
        let r: Result<(), Report> = async {
            let mut s = Servers::open(f, true)?;
            let gs = Arc::new(GrandSlam::new(s.get_client_info().await?, false, None).await?);
            s.provision(&gs, false).await?;
            for (i, u) in f.all.iter().enumerate() {
                let r = match timeout(PATIENCE, s.all[i].get_anisette_data()).await {
                    Ok(Ok(AnisetteDataResponse::Data(_))) => "좋음".to_string(),
                    Ok(Ok(other)) => format!("{other:?}"),
                    Ok(Err(e)) => format!("{}", e.format_current_context()),
                    Err(_) => "답하지 않음".into(),
                };
                out.push(json!([f.name, u, r]));
            }
            Ok(())
        }
        .await;
        if let Err(e) = r {
            out.push(json!([f.name, "", crate::fail::Fail::from(e)]));
        }
    }
    json!(out)
}
